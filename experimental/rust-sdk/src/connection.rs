//! Framed protobuf messages and request matching over a wandb-core socket.

use std::collections::{HashMap, hash_map::Entry};
use std::io::{self, BufReader, Read, Write};
use std::net::{Shutdown, TcpStream};
#[cfg(unix)]
use std::os::unix::net::UnixStream;
use std::sync::{Arc, Mutex, mpsc};
use std::thread::{self, JoinHandle};
use std::time::Duration;

use prost::Message;

use crate::error::{Error, Result};
use crate::launcher::Transport;
use crate::wandb_internal as pb;

const FRAME_MAGIC: u8 = b'W';
const HEADER_LEN: usize = 5;
// The scanner in core/pkg/server/connection.go caps the entire frame at 2 GiB.
const MAX_BODY_LEN: usize = (1 << 31) - HEADER_LEN;
// Bound writes even when wandb-core has stopped reading, including during teardown.
const WRITE_TIMEOUT: Duration = Duration::from_secs(30);

type Waiters = HashMap<String, mpsc::Sender<pb::ServerResponse>>;

/// Closing the socket and registering a waiter must agree on whether the
/// connection is open. None means closed and drops all the waiting senders.
#[derive(Debug)]
struct Pending(Mutex<Option<Waiters>>);

impl Pending {
    fn register(&self, key: &str) -> Result<mpsc::Receiver<pb::ServerResponse>> {
        let mut pending = self.0.lock().map_err(|_| Error::ConnectionClosed)?;
        let waiters = pending.as_mut().ok_or(Error::ConnectionClosed)?;
        let Entry::Vacant(entry) = waiters.entry(key.to_owned()) else {
            return Err(Error::InvalidInput("duplicate request ID".into()));
        };
        let (sender, receiver) = mpsc::channel();
        entry.insert(sender);
        Ok(receiver)
    }

    fn remove(&self, key: &str) -> Option<mpsc::Sender<pb::ServerResponse>> {
        self.0.lock().ok()?.as_mut()?.remove(key)
    }

    fn is_closed(&self) -> bool {
        self.0.lock().map_or(true, |pending| pending.is_none())
    }

    fn close(&self) {
        if let Ok(mut pending) = self.0.lock() {
            *pending = None;
        }
    }
}

/// Writers serialize entire frames. A single reader dispatches responses
/// independently, so a blocked write cannot delay other callers' responses.
#[derive(Debug)]
pub(crate) struct Connection {
    writer: Mutex<Socket>,
    pending: Arc<Pending>,
    reader: Option<JoinHandle<()>>,
}

impl Connection {
    pub fn connect(transport: &Transport) -> Result<Self> {
        let socket = match transport {
            #[cfg(unix)]
            Transport::Unix(path) => Socket::Unix(UnixStream::connect(path)?),
            Transport::Tcp(port) => Socket::Tcp(TcpStream::connect(("127.0.0.1", *port))?),
        };
        Self::from_socket(socket, WRITE_TIMEOUT)
    }

    fn from_socket(socket: Socket, write_timeout: Duration) -> Result<Self> {
        socket.set_write_timeout(write_timeout)?;
        let receiver = socket.try_clone()?;
        let pending = Arc::new(Pending(Mutex::new(Some(HashMap::new()))));
        let reader_pending = Arc::clone(&pending);
        let reader = thread::Builder::new()
            .name("wandb-reader".into())
            .spawn(move || {
                let mut reader = BufReader::new(receiver);
                let result = read_responses(&mut reader, &reader_pending);
                reader_pending.close();
                reader.get_ref().shutdown();
                if let Err(error) = result {
                    tracing::debug!(%error, "wandb-core reader stopped");
                }
            })?;

        Ok(Self {
            writer: Mutex::new(socket),
            pending,
            reader: Some(reader),
        })
    }

    /// Sends a request without waiting for a response.
    pub fn notify(&self, request: &pb::ServerRequest) -> Result<()> {
        let frame = encode_frame(request)?;
        let mut writer = self.writer.lock().map_err(|_| Error::ConnectionClosed)?;
        if self.pending.is_closed() {
            return Err(Error::ConnectionClosed);
        }
        if let Err(error) = writer.write_all(&frame) {
            // The peer may have received a partial frame. Any further bytes
            // could be interpreted as a continuation of the broken message.
            self.pending.close();
            writer.shutdown();
            return Err(error.into());
        }
        Ok(())
    }

    /// Sends a request and waits for the response with the matching ID.
    pub fn request(
        &self,
        request: &pb::ServerRequest,
        timeout: Duration,
    ) -> Result<pb::ServerResponse> {
        let key = &request.request_id;
        let receiver = self.pending.register(key)?;
        if let Err(error) = self.notify(request) {
            self.pending.remove(key);
            return Err(error);
        }

        match receiver.recv_timeout(timeout) {
            Ok(response) => match response.server_response_type {
                Some(pb::server_response::ServerResponseType::ErrorResponse(error)) => {
                    Err(Error::Server(error.message))
                }
                _ => Ok(response),
            },
            Err(mpsc::RecvTimeoutError::Timeout) => {
                self.pending.remove(key);
                let _ = self.notify(&pb::ServerRequest {
                    server_request_type: Some(pb::server_request::ServerRequestType::Cancel(
                        pb::ServerCancelRequest {
                            request_id: key.to_owned(),
                        },
                    )),
                    ..Default::default()
                });
                Err(Error::Timeout(timeout))
            }
            Err(mpsc::RecvTimeoutError::Disconnected) => Err(Error::ConnectionClosed),
        }
    }

    /// Interrupts the blocking read and waits for the reader to exit.
    pub fn close(&mut self) {
        if let Some(reader) = self.reader.take() {
            self.pending.close();
            match self.writer.get_mut() {
                Ok(socket) => socket.shutdown(),
                Err(poisoned) => poisoned.get_ref().shutdown(),
            }
            let _ = reader.join();
        }
    }
}

impl Drop for Connection {
    fn drop(&mut self) {
        self.close();
    }
}

fn read_responses(reader: &mut impl Read, pending: &Pending) -> io::Result<()> {
    while let Some(body) = read_frame(reader)? {
        let response = pb::ServerResponse::decode(body.as_slice())
            .map_err(|error| io::Error::new(io::ErrorKind::InvalidData, error))?;
        if let Some(sender) = pending.remove(response_key(&response)) {
            // The caller may already have timed out.
            let _ = sender.send(response);
        }
    }
    Ok(())
}

fn response_key(response: &pb::ServerResponse) -> &str {
    // Authentication responses echo _info instead of request_id.
    if response.request_id.is_empty()
        && let Some(pb::server_response::ServerResponseType::AuthenticateResponse(auth)) =
            &response.server_response_type
        && let Some(info) = &auth.info
    {
        return &info.stream_id;
    }
    &response.request_id
}

fn checked_body_len(len: usize) -> Result<u32> {
    u32::try_from(len)
        .ok()
        .filter(|_| len <= MAX_BODY_LEN)
        .ok_or_else(|| Error::InvalidInput(format!("wandb-core message too large ({len} bytes)")))
}

fn encode_frame(message: &impl Message) -> Result<Vec<u8>> {
    let len = message.encoded_len();
    let body_len = checked_body_len(len)?;
    let mut frame = Vec::new();
    frame
        .try_reserve_exact(HEADER_LEN + len)
        .map_err(io::Error::other)?;
    frame.push(FRAME_MAGIC);
    frame.extend_from_slice(&body_len.to_le_bytes());
    message.encode(&mut frame).map_err(io::Error::other)?;
    Ok(frame)
}

/// A clean EOF is valid only between frames. Grow the buffer as bytes arrive
/// so a corrupt length alone cannot trigger a multi-gigabyte allocation.
fn read_frame(reader: &mut impl Read) -> io::Result<Option<Vec<u8>>> {
    let mut header = [0u8; HEADER_LEN];
    match reader.read_exact(&mut header[..1]) {
        Err(error) if error.kind() == io::ErrorKind::UnexpectedEof => return Ok(None),
        result => result?,
    }
    reader.read_exact(&mut header[1..])?;
    let [magic, a, b, c, d] = header;
    if magic != FRAME_MAGIC {
        return Err(io::Error::new(
            io::ErrorKind::InvalidData,
            "invalid wandb-core frame magic",
        ));
    }
    let len = u32::from_le_bytes([a, b, c, d]);
    if len as usize > MAX_BODY_LEN {
        return Err(io::Error::new(
            io::ErrorKind::InvalidData,
            "wandb-core frame too large",
        ));
    }
    let mut body = Vec::with_capacity((len as usize).min(8192));
    reader.take(u64::from(len)).read_to_end(&mut body)?;
    if body.len() != len as usize {
        return Err(io::Error::new(
            io::ErrorKind::UnexpectedEof,
            "truncated wandb-core frame",
        ));
    }
    Ok(Some(body))
}

#[derive(Debug)]
enum Socket {
    #[cfg(unix)]
    Unix(UnixStream),
    Tcp(TcpStream),
}

impl Socket {
    fn try_clone(&self) -> io::Result<Self> {
        match self {
            #[cfg(unix)]
            Self::Unix(s) => s.try_clone().map(Self::Unix),
            Self::Tcp(s) => s.try_clone().map(Self::Tcp),
        }
    }

    fn set_write_timeout(&self, timeout: Duration) -> io::Result<()> {
        match self {
            #[cfg(unix)]
            Self::Unix(s) => s.set_write_timeout(Some(timeout)),
            Self::Tcp(s) => s.set_write_timeout(Some(timeout)),
        }
    }

    fn write_all(&mut self, frame: &[u8]) -> io::Result<()> {
        match self {
            #[cfg(unix)]
            Self::Unix(s) => s.write_all(frame),
            Self::Tcp(s) => s.write_all(frame),
        }
    }

    fn shutdown(&self) {
        let _ = match self {
            #[cfg(unix)]
            Self::Unix(s) => s.shutdown(Shutdown::Both),
            Self::Tcp(s) => s.shutdown(Shutdown::Both),
        };
    }
}

impl Read for Socket {
    fn read(&mut self, buf: &mut [u8]) -> io::Result<usize> {
        match self {
            #[cfg(unix)]
            Self::Unix(s) => s.read(buf),
            Self::Tcp(s) => s.read(buf),
        }
    }
}

#[cfg(test)]
mod tests {
    use std::net::TcpListener;

    use super::*;
    use pb::server_request::ServerRequestType;
    use pb::server_response::ServerResponseType;

    const TIMEOUT: Duration = Duration::from_secs(5);

    fn connected_pair() -> (Connection, TcpStream) {
        let listener = TcpListener::bind(("127.0.0.1", 0)).unwrap();
        let transport = Transport::Tcp(listener.local_addr().unwrap().port());
        let conn = Connection::connect(&transport).unwrap();
        let (peer, _) = listener.accept().unwrap();
        peer.set_read_timeout(Some(TIMEOUT)).unwrap();
        (conn, peer)
    }

    fn read_request(peer: &mut TcpStream) -> pb::ServerRequest {
        let body = read_frame(peer).unwrap().unwrap();
        pb::ServerRequest::decode(body.as_slice()).unwrap()
    }

    fn init_request(id: &str) -> pb::ServerRequest {
        pb::ServerRequest {
            request_id: id.to_owned(),
            server_request_type: Some(ServerRequestType::InformInit(
                pb::ServerInformInitRequest::default(),
            )),
        }
    }

    #[test]
    fn concurrent_requests_match_out_of_order_responses() {
        let (conn, mut peer) = connected_pair();
        thread::scope(|scope| {
            let first = scope.spawn(|| conn.request(&init_request("first"), TIMEOUT));
            let second = scope.spawn(|| conn.request(&init_request("second"), TIMEOUT));
            let requests = [read_request(&mut peer), read_request(&mut peer)];
            for request in requests.into_iter().rev() {
                // Core acknowledges InformInit with just the request ID.
                let response = pb::ServerResponse {
                    request_id: request.request_id,
                    ..Default::default()
                };
                peer.write_all(&encode_frame(&response).unwrap()).unwrap();
            }
            assert_eq!(first.join().unwrap().unwrap().request_id, "first");
            assert_eq!(second.join().unwrap().unwrap().request_id, "second");
        });
    }

    #[test]
    fn authentication_matches_echoed_stream_id() {
        let (conn, mut peer) = connected_pair();
        let request = pb::ServerRequest {
            request_id: "auth".into(),
            server_request_type: Some(ServerRequestType::Authenticate(
                pb::ServerAuthenticateRequest {
                    info: Some(pb::RecordInfo {
                        stream_id: "auth".into(),
                        ..Default::default()
                    }),
                    ..Default::default()
                },
            )),
        };
        thread::scope(|scope| {
            let waiter = scope.spawn(|| conn.request(&request, TIMEOUT));
            let Some(ServerRequestType::Authenticate(auth)) =
                read_request(&mut peer).server_request_type
            else {
                panic!("expected authenticate request")
            };
            let response = pb::ServerResponse {
                server_response_type: Some(ServerResponseType::AuthenticateResponse(
                    pb::ServerAuthenticateResponse {
                        default_entity: "team".into(),
                        info: auth.info,
                        ..Default::default()
                    },
                )),
                ..Default::default()
            };
            peer.write_all(&encode_frame(&response).unwrap()).unwrap();
            assert_eq!(waiter.join().unwrap().unwrap(), response);
        });
    }

    #[test]
    fn timeout_cancels_the_request_and_releases_its_id() {
        let (conn, mut peer) = connected_pair();
        let result = conn.request(&init_request("missing"), Duration::from_millis(10));
        assert!(matches!(result, Err(Error::Timeout(_))));
        assert_eq!(read_request(&mut peer).request_id, "missing");
        assert!(matches!(
            read_request(&mut peer).server_request_type,
            Some(ServerRequestType::Cancel(cancel)) if cancel.request_id == "missing"
        ));
        assert!(conn.pending.register("missing").is_ok());
    }

    #[test]
    fn malformed_response_wakes_waiters_and_stops_writes() {
        let (conn, mut peer) = connected_pair();
        thread::scope(|scope| {
            let waiter = scope.spawn(|| conn.request(&init_request("one"), TIMEOUT));
            assert_eq!(read_request(&mut peer).request_id, "one");
            // Invalid protobuf field number zero, inside a valid frame.
            peer.write_all(&[FRAME_MAGIC, 1, 0, 0, 0, 0]).unwrap();
            assert!(matches!(
                waiter.join().unwrap(),
                Err(Error::ConnectionClosed)
            ));
            assert!(matches!(
                conn.notify(&init_request("two")),
                Err(Error::ConnectionClosed)
            ));
        });
    }

    #[test]
    fn close_is_idempotent_and_blocks_further_requests() {
        let (mut conn, _peer) = connected_pair();
        conn.close();
        conn.close();
        assert!(matches!(
            conn.request(&init_request("one"), TIMEOUT),
            Err(Error::ConnectionClosed)
        ));
    }

    #[cfg(unix)]
    #[test]
    fn stalled_write_closes_the_connection() {
        let (socket, _peer) = UnixStream::pair().unwrap();
        let conn =
            Connection::from_socket(Socket::Unix(socket), Duration::from_millis(50)).unwrap();
        let waiter = conn.pending.register("waiting").unwrap();
        let request = init_request(&"x".repeat(8 * 1024 * 1024));
        assert!(matches!(conn.notify(&request), Err(Error::Io(_))));
        assert!(matches!(
            waiter.recv_timeout(TIMEOUT),
            Err(mpsc::RecvTimeoutError::Disconnected)
        ));
        assert!(matches!(
            conn.notify(&init_request("two")),
            Err(Error::ConnectionClosed)
        ));
    }

    #[test]
    fn outgoing_messages_must_fit_the_core_scanner() {
        assert_eq!(checked_body_len(MAX_BODY_LEN).unwrap(), 0x7fff_fffb);
        assert!(checked_body_len(MAX_BODY_LEN + 1).is_err());
        assert!(checked_body_len(usize::MAX).is_err());
    }

    #[test]
    fn frame_reader_distinguishes_eof_truncation_and_invalid_headers() {
        assert!(read_frame(&mut &b""[..]).unwrap().is_none());
        for mut bytes in [&b"W"[..], b"W\x02\0\0\0a", b"W\xfb\xff\xff\x7f"] {
            assert_eq!(
                read_frame(&mut bytes).unwrap_err().kind(),
                io::ErrorKind::UnexpectedEof
            );
        }
        for bytes in [b"X\0\0\0\0", b"W\xfc\xff\xff\x7f", b"W\xff\xff\xff\xff"] {
            assert_eq!(
                read_frame(&mut &bytes[..]).unwrap_err().kind(),
                io::ErrorKind::InvalidData
            );
        }
    }
}
