//! System metrics service for the Weights & Biases SDK.
//!
//! This service collects system metrics from various sources and exposes them via gRPC.
//!
//! Metrics are collected from the following sources:
//! - Nvidia GPUs via NVML and DCGM (Linux and Windows only)
//! - Apple ARM Mac GPUs and CPUs (ARM Mac only)
//! - AMD GPUs (Linux only)
//! - Google TPUs via libtpu (Linux only)
//! - AWS Trainium via neuron-monitor (Linux only)
//! - Host CPU, memory, disk and network via sysinfo, plus cgroup v2 limits on Linux
//! - OpenMetrics and DCGM exporter endpoints over HTTP

mod host;
mod job;
mod metrics;
mod monitors;
mod record;
mod scrape;
mod subscriptions;
#[allow(dead_code)]
mod wandb_internal;

// Platform-specific modules
#[cfg(target_os = "linux")]
mod gpu_amd;
#[cfg(all(target_os = "macos", target_arch = "aarch64"))]
mod gpu_apple;
#[cfg(all(target_os = "macos", target_arch = "aarch64"))]
mod gpu_apple_sources;
#[cfg(any(target_os = "linux", target_os = "windows"))]
mod gpu_nvidia;
#[cfg(target_os = "linux")]
mod gpu_nvidia_dcgm;
#[cfg(target_os = "linux")]
#[allow(dead_code)] // items used via dyn Collector dispatch; rustc can't trace through async_trait
mod tpu_libtpu;
#[cfg(target_os = "linux")]
#[allow(dead_code)]
#[path = "tpu.monitoring.runtime.rs"]
mod tpu_runtime;
#[cfg(target_os = "linux")]
mod trainium;

use clap::Parser;
use env_logger::Builder;
use log::{LevelFilter, debug};
use std::collections::HashMap;
use std::io::Write;
use std::sync::Arc;
use subtle::ConstantTimeEq;
use tokio::net::TcpListener;
use tokio::sync::OnceCell;
use tokio::task::JoinHandle;
use tokio_stream::wrappers::{ReceiverStream, TcpListenerStream};
use tonic::{Request, Response, Status, transport::Server};

use wandb_internal::{
    EnvironmentRecord, GetMetadataRequest, GetMetadataResponse, Record, SubscribeRequest,
    SubscribeResponse, TearDownRequest, TearDownResponse,
    record::RecordType,
    system_monitor_service_server::{SystemMonitorService, SystemMonitorServiceServer},
};

use monitors::Collectors;
use subscriptions::Subscriptions;

// Unix-specific imports
#[cfg(not(target_os = "windows"))]
use tokio::net::UnixListener;
#[cfg(not(target_os = "windows"))]
use tokio_stream::wrappers::UnixListenerStream;

/// Command-line arguments for the system metrics service.
#[derive(Parser, Debug)]
#[command(author, version, about, long_about=None)]
struct Args {
    /// Parent process ID.
    ///
    /// If provided, the program will exit if the parent process is no longer alive.
    #[arg(long, default_value_t = 0)]
    parent_pid: i32,

    /// Verbose logging.
    ///
    /// If set, the program will log debug messages.
    #[arg(short, long, default_value_t = false)]
    verbose: bool,

    /// Enable DCGM profiling.
    ///
    /// If set, the program will attempt to use DCGM for
    /// collection Nvidia GPU performance metrics.
    #[arg(long, default_value_t = false)]
    enable_dcgm_profiling: bool,

    /// Whether to listen on a localhost socket.
    ///
    /// This is less secure than Unix sockets, but not all clients support them.
    /// On Windows, this is always true regardless of the flag.
    #[arg(long, default_value_t = false)]
    listen_on_localhost: bool,

    /// Read a bearer token from stdin and require it on every RPC.
    #[arg(long)]
    auth_token_stdin: bool,
}

/// Only the launching wandb-core should be able to use its sidecar, even
/// when the listener falls back to a TCP port shared by all local users.
#[derive(Clone)]
struct Auth(Option<String>);

impl tonic::service::Interceptor for Auth {
    fn call(&mut self, mut request: Request<()>) -> Result<Request<()>, Status> {
        if let Some(expected) = &self.0 {
            let valid = request
                .metadata_mut()
                .remove("authorization")
                .is_some_and(|value| {
                    bool::from(value.as_encoded_bytes().ct_eq(expected.as_bytes()))
                });
            if !valid {
                return Err(Status::unauthenticated("invalid sidecar token"));
            }
        }
        Ok(request)
    }
}

/// System monitor service implementation.
pub struct SystemMonitorServiceImpl {
    /// Sender handle for the shutdown channel.
    shutdown_sender: Arc<tokio::sync::Mutex<Option<tokio::sync::oneshot::Sender<()>>>>,
    /// Handle to the task that monitors the parent process.
    parent_monitor_handle: Option<JoinHandle<()>>,
    /// The metric sources available on this machine.
    collectors: Arc<Collectors>,
    /// The clients receiving metrics and the clock that serves them.
    subscriptions: Arc<Subscriptions>,
    /// Static facts about the machine, gathered on the first request.
    metadata: OnceCell<EnvironmentRecord>,
}

impl SystemMonitorServiceImpl {
    fn new(
        parent_pid: i32,
        enable_dcgm_profiling: bool,
        shutdown_sender: Arc<tokio::sync::Mutex<Option<tokio::sync::oneshot::Sender<()>>>>,
    ) -> Self {
        let collectors = Arc::new(Collectors::new(enable_dcgm_profiling));
        let subscriptions = Arc::new(Subscriptions::new());
        tokio::spawn(subscriptions::run(
            subscriptions.clone(),
            collectors.clone(),
        ));

        let mut system_monitor = SystemMonitorServiceImpl {
            shutdown_sender: shutdown_sender.clone(),
            parent_monitor_handle: None,
            collectors,
            subscriptions,
            metadata: OnceCell::new(),
        };

        // An async task that monitors the parent process id, if provided.
        if parent_pid > 0 {
            let shutdown_sender_clone = shutdown_sender.clone();
            let handle = tokio::spawn(async move {
                loop {
                    tokio::time::sleep(std::time::Duration::from_secs(5)).await;
                    if !is_parent_alive(parent_pid) {
                        // Trigger shutdown
                        let mut sender = shutdown_sender_clone.lock().await;
                        if let Some(sender) = sender.take() {
                            sender.send(()).ok();
                        }
                        break;
                    }
                }
            });
            system_monitor.parent_monitor_handle = Some(handle);
        };

        system_monitor
    }
}

/// The gRPC service implementation for the system monitor.
#[tonic::async_trait]
impl SystemMonitorService for SystemMonitorServiceImpl {
    /// Tear down the system monitor service.
    async fn tear_down(
        &self,
        _request: Request<TearDownRequest>,
    ) -> Result<Response<TearDownResponse>, Status> {
        debug!("Received a TearDown request");

        self.collectors.shutdown();

        // Signal the gRPC server to shutdown
        let mut sender = self.shutdown_sender.lock().await;
        if let Some(sender) = sender.take() {
            sender.send(()).unwrap();
        }

        Ok(Response::new(TearDownResponse {}))
    }

    /// Get static metadata about the system.
    async fn get_metadata(
        &self,
        request: Request<GetMetadataRequest>,
    ) -> Result<Response<GetMetadataResponse>, Status> {
        debug!("Received a GetMetadata request");

        let metadata = self
            .metadata
            .get_or_init(|| async {
                let sample = self.collectors.collect_metrics(Vec::new()).await;
                let samples: HashMap<String, &metrics::MetricValue> = sample
                    .metrics
                    .iter()
                    .map(|(name, value)| (name.to_string(), value))
                    .collect();
                self.collectors.collect_metadata(&samples).await
            })
            .await;
        let mut metadata = metadata.clone();
        self.collectors
            .probe(&request.into_inner(), &mut metadata)
            .await;

        let record = Record {
            record_type: Some(RecordType::Environment(metadata)),
            ..Default::default()
        };

        let response = GetMetadataResponse {
            record: Some(record),
        };

        Ok(Response::new(response))
    }

    type SubscribeStream = ReceiverStream<Result<SubscribeResponse, Status>>;

    /// Stream system metrics at the subscriber's interval.
    async fn subscribe(
        &self,
        request: Request<SubscribeRequest>,
    ) -> Result<Response<Self::SubscribeStream>, Status> {
        debug!(
            "Received a Subscribe request from {}",
            request.get_ref().subscriber_id
        );

        let rx = self.subscriptions.add(&request.into_inner())?;
        Ok(Response::new(ReceiverStream::new(rx)))
    }
}

/// Check if the parent process is still alive
#[cfg(not(target_os = "windows"))]
fn is_parent_alive(parent_pid: i32) -> bool {
    use nix::unistd::getppid;
    getppid() == nix::unistd::Pid::from_raw(parent_pid)
}

#[cfg(target_os = "windows")]
fn is_parent_alive(parent_pid: i32) -> bool {
    // TODO: implement
    true
}

/// Listener types for different platforms
enum ListenerType {
    Tcp(TcpListenerStream),
    #[cfg(not(target_os = "windows"))]
    Unix(UnixListenerStream),
}

/// A bound listener and the address line printed for wandb-core.
struct BoundListener {
    stream: ListenerType,
    token: String,
    /// Why the Unix socket was not used, if it was attempted.
    unix_error: Option<Box<dyn std::error::Error>>,
}

/// Bind the listener.
///
/// A Unix socket in the temp directory is preferred. If it cannot be bound
/// or connected to, as when the path is too long for `sun_path` or the
/// filesystem does not support sockets, a localhost TCP socket is used.
///
/// This runs before the logger is set up, so it does not log.
async fn create_listener(args: &Args) -> Result<BoundListener, Box<dyn std::error::Error>> {
    #[cfg(not(target_os = "windows"))]
    let unix_error = if args.listen_on_localhost {
        None
    } else {
        match bind_unix_socket(args.parent_pid) {
            Ok((listener, socket_path)) => {
                let token = format!("unix={}", socket_path.display());

                // `UnixListener` does not unlink its socket file on drop;
                // a Drop guard parked in a tokio task cleans it up when the
                // runtime shuts down (or on SIGINT).
                struct SocketCleanup(std::path::PathBuf);
                impl Drop for SocketCleanup {
                    fn drop(&mut self) {
                        let _ = std::fs::remove_file(&self.0);
                    }
                }
                let cleanup = SocketCleanup(socket_path);
                tokio::spawn(async move {
                    let _cleanup = cleanup;
                    tokio::signal::ctrl_c().await.ok();
                });

                return Ok(BoundListener {
                    stream: ListenerType::Unix(UnixListenerStream::new(listener)),
                    token,
                    unix_error: None,
                });
            }
            Err(e) => Some(e),
        }
    };
    #[cfg(target_os = "windows")]
    let unix_error = None;

    let listener = TcpListener::bind((std::net::Ipv4Addr::LOCALHOST, 0)).await?;
    let token = format!("sock={}", listener.local_addr()?.port());
    Ok(BoundListener {
        stream: ListenerType::Tcp(TcpListenerStream::new(listener)),
        token,
        unix_error,
    })
}

/// Bind a Unix socket in the temp directory and check that it accepts
/// connections.
#[cfg(not(target_os = "windows"))]
fn bind_unix_socket(
    parent_pid: i32,
) -> Result<(UnixListener, std::path::PathBuf), Box<dyn std::error::Error>> {
    let time_stamp = std::time::SystemTime::now()
        .duration_since(std::time::UNIX_EPOCH)
        .expect("time should go forward")
        .as_millis();
    let socket_path = std::env::temp_dir().join(format!(
        "wandb_symon-{}-{}-{}.sock",
        parent_pid,
        std::process::id(),
        time_stamp
    ));
    if socket_path.to_str().is_none() {
        return Err("Invalid UTF-8 sequence in socket path".into());
    }

    let _ = std::fs::remove_file(&socket_path);
    let listener = std::os::unix::net::UnixListener::bind(&socket_path)?;
    if let Err(e) = std::os::unix::net::UnixStream::connect(&socket_path) {
        let _ = std::fs::remove_file(&socket_path);
        return Err(e.into());
    }
    listener.set_nonblocking(true)?;
    Ok((UnixListener::from_std(listener)?, socket_path))
}

/// Initialize logger that writes to a file in the wandb cache directory.
/// Returns the open file handle (must be kept alive for the logger's lifetime).
/// Falls back to stderr if the log file cannot be created.
fn init_file_logger(level: LevelFilter) -> Option<std::fs::File> {
    let cache_dir = std::env::var("WANDB_CACHE_DIR")
        .ok()
        .filter(|s| !s.is_empty())
        .unwrap_or_else(|| {
            // Match Go's os.UserCacheDir(): $HOME/.cache on Linux, $HOME/Library/Caches on macOS.
            let home = std::env::var("HOME").unwrap_or_else(|_| "/tmp".to_string());
            #[cfg(target_os = "macos")]
            {
                format!("{home}/Library/Caches")
            }
            #[cfg(not(target_os = "macos"))]
            {
                format!("{home}/.cache")
            }
        });

    let log_dir = std::path::PathBuf::from(&cache_dir)
        .join("wandb")
        .join("logs");
    if let Err(e) = std::fs::create_dir_all(&log_dir) {
        eprintln!(
            "wandb-symon: failed to create log dir {}: {e}",
            log_dir.display()
        );
        Builder::new().filter_level(level).init();
        return None;
    }

    let timestamp = chrono::Local::now().format("%Y%m%d_%H%M%S");
    let log_path = log_dir.join(format!("symon-debug-{timestamp}.log"));

    match std::fs::OpenOptions::new()
        .create(true)
        .append(true)
        .open(&log_path)
    {
        Ok(file) => {
            let writer = file.try_clone().expect("failed to clone log file handle");
            Builder::new()
                .filter_level(level)
                .target(env_logger::Target::Pipe(Box::new(writer)))
                .format(|buf, record| {
                    writeln!(
                        buf,
                        "{} [{}] {}:{} {}",
                        chrono::Local::now().format("%Y-%m-%dT%H:%M:%S%.3f"),
                        record.level(),
                        record.file().unwrap_or("?"),
                        record.line().unwrap_or(0),
                        record.args(),
                    )
                })
                .init();
            Some(file)
        }
        Err(e) => {
            eprintln!(
                "wandb-symon: failed to open log file {}: {e}",
                log_path.display()
            );
            Builder::new().filter_level(level).init();
            None
        }
    }
}

/// Main entry point for the system metrics service.
#[tokio::main]
async fn main() -> Result<(), Box<dyn std::error::Error>> {
    // Parse command-line arguments.
    let args = Args::parse();
    let auth = if args.auth_token_stdin {
        let token = std::io::read_to_string(std::io::stdin())?;
        if token.is_empty() {
            return Err("missing sidecar token".into());
        }
        Auth(Some(format!("Bearer {token}")))
    } else {
        Auth(None)
    };

    // Publish the address on stdout before anything that may be slow, such as
    // opening the debug log on a network home directory or initializing drivers.
    let listener = create_listener(&args).await?;
    writeln!(std::io::stdout(), "{}", listener.token)?;
    std::io::stdout().flush()?;

    // The TLS provider for HTTPS scrapes; ring keeps aws-lc out of the build.
    rustls::crypto::ring::default_provider()
        .install_default()
        .ok();

    // Initialize logging — write to a persistent file matching wandb-core's pattern:
    //   {cache_dir}/wandb/logs/symon-debug-{timestamp}.log
    let wandb_debug = std::env::var("WANDB_DEBUG")
        .ok()
        .is_some_and(|v| !v.is_empty() && v != "0" && v.to_lowercase() != "false");
    let logging_level = if args.verbose || wandb_debug {
        LevelFilter::Debug
    } else {
        LevelFilter::Info
    };
    let _log_guard = init_file_logger(logging_level);
    debug!("Starting system metrics service on {}", listener.token);
    if let Some(e) = &listener.unix_error {
        log::warn!("Unix socket unavailable, listening on localhost: {e}");
    }

    // Create the channel for service shutdown signals.
    let (shutdown_sender, shutdown_receiver) = tokio::sync::oneshot::channel::<()>();
    let shutdown_sender = Arc::new(tokio::sync::Mutex::new(Some(shutdown_sender)));

    let system_monitor_service = SystemMonitorServiceImpl::new(
        args.parent_pid,
        args.enable_dcgm_profiling,
        shutdown_sender.clone(),
    );

    let service = SystemMonitorServiceServer::with_interceptor(system_monitor_service, auth);
    let server_builder = Server::builder().add_service(service);

    let shutdown_signal = async {
        shutdown_receiver.await.ok();
        debug!("Server is shutting down...");
    };

    match listener.stream {
        ListenerType::Tcp(stream) => {
            server_builder
                .serve_with_incoming_shutdown(stream, shutdown_signal)
                .await?;
        }
        #[cfg(not(target_os = "windows"))]
        ListenerType::Unix(stream) => {
            server_builder
                .serve_with_incoming_shutdown(stream, shutdown_signal)
                .await?;
        }
    }

    Ok(())
}

#[test]
fn requires_the_launch_token_and_strips_it_before_dispatch() {
    use tonic::service::Interceptor;

    let request = |header: &str| {
        let mut request = Request::new(());
        request
            .metadata_mut()
            .insert("authorization", header.parse().unwrap());
        request
    };
    let mut auth = Auth(Some("Bearer secret".into()));
    for invalid in [Request::new(()), request("Bearer wrong")] {
        assert_eq!(
            auth.call(invalid).unwrap_err().code(),
            tonic::Code::Unauthenticated
        );
    }
    let accepted = auth.call(request("Bearer secret")).unwrap();
    assert!(!accepted.metadata().contains_key("authorization"));
    assert!(Auth(None).call(Request::new(())).is_ok());
}
