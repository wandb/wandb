use bytes::Bytes;
use parquet::errors::Result as ParquetResult;
use parquet::file::reader::{ChunkReader, Length};
use std::ffi::{c_char, CStr, CString};
use std::io::{Error as IoError, ErrorKind, Read, Result as IoResult, Seek, SeekFrom};
use std::sync::{Arc, OnceLock, RwLock};

// Matches Go's readHTTPRange. A zero-length buffer requests the file size.
// Other calls return the number of bytes read. Negative means an error.
type ReadRange = unsafe extern "C" fn(
    url: *const c_char,
    offset: i64,
    dst: *mut u8,
    len: usize,
    error: *mut u8,
    error_len: usize,
) -> i64;

static READ_RANGE: OnceLock<ReadRange> = OnceLock::new();

/// Register the host's HTTP implementation before opening remote readers.
///
/// # Safety
///
/// The callback must remain valid for the process lifetime, be thread-safe,
/// and access the buffers only during the call, within the supplied bounds.
#[no_mangle]
pub unsafe extern "C" fn register_http_reader(callback: ReadRange) {
    let _ = READ_RANGE.set(callback);
}

fn request(url: &CStr, offset: i64, buf: &mut [u8]) -> IoResult<i64> {
    let read = READ_RANGE
        .get()
        .ok_or_else(|| IoError::other("HTTP reader not registered"))?;
    let mut error = [0u8; 512];
    // SAFETY: The callback borrows the URL and both slices for this call only.
    let n = unsafe {
        read(
            url.as_ptr(),
            offset,
            if buf.is_empty() {
                std::ptr::null_mut()
            } else {
                buf.as_mut_ptr()
            },
            buf.len(),
            error.as_mut_ptr(),
            error.len(),
        )
    };
    if n < 0 {
        let end = error.iter().position(|&b| b == 0).unwrap_or(error.len());
        return Err(IoError::other(
            String::from_utf8_lossy(&error[..end]).into_owned(),
        ));
    }
    Ok(n)
}

pub struct HttpFileReader {
    url: Arc<CString>,
    file_size: i64,
    position: i64,
    // Shared buffer across all readers for the same file
    read_buffer: Arc<RwLock<Option<ReadBuffer>>>,
}

// Buffer for small sequential reads via Read trait
struct ReadBuffer {
    data: Vec<u8>,
    start_offset: i64,
}

impl HttpFileReader {
    pub fn new(url: String) -> IoResult<Self> {
        let url = CString::new(url)?;
        let file_size = request(&url, 0, &mut [])?;
        Ok(HttpFileReader {
            url: Arc::new(url),
            file_size,
            position: 0,
            read_buffer: Arc::new(RwLock::new(None)),
        })
    }

    /// Start a new cursor with the same URL and shared read buffer.
    fn new_with_shared(&self) -> Self {
        HttpFileReader {
            url: Arc::clone(&self.url),
            file_size: self.file_size,
            position: 0,
            read_buffer: Arc::clone(&self.read_buffer),
        }
    }

    /// Read at specific offset - similar to Go's ReadAt
    pub fn read_at(&self, buf: &mut [u8], offset: i64) -> IoResult<usize> {
        if offset < 0 {
            return Err(IoError::new(ErrorKind::InvalidInput, "negative offset"));
        }

        if buf.is_empty() || offset >= self.file_size {
            return Ok(0);
        }

        let len = (self.file_size - offset).min(buf.len() as i64) as usize;
        let n = request(&self.url, offset, &mut buf[..len])?;
        if n != len as i64 {
            return Err(IoError::new(
                ErrorKind::UnexpectedEof,
                "incomplete range read",
            ));
        }
        Ok(len)
    }
}

impl Read for HttpFileReader {
    fn read(&mut self, buf: &mut [u8]) -> IoResult<usize> {
        if buf.is_empty() || self.position >= self.file_size {
            return Ok(0);
        }

        // Try to serve from the shared buffer first
        {
            let buffer_lock = self.read_buffer.read().unwrap();
            if let Some(ref buffer) = *buffer_lock {
                let buffer_end = buffer.start_offset + buffer.data.len() as i64;
                if self.position >= buffer.start_offset && self.position < buffer_end {
                    let offset = (self.position - buffer.start_offset) as usize;
                    let available = buffer.data.len() - offset;
                    let to_copy = std::cmp::min(buf.len(), available);

                    buf[..to_copy].copy_from_slice(&buffer.data[offset..offset + to_copy]);
                    self.position += to_copy as i64;

                    return Ok(to_copy);
                }
            }
        } // Release read lock

        // Prefetch up to 1 MiB to amortize range requests for small reads.
        const BUFFER_SIZE: usize = 1024 * 1024;
        let remaining = (self.file_size - self.position) as usize;
        let mut data = vec![0u8; BUFFER_SIZE.min(remaining)];
        let n = self.read_at(&mut data, self.position)?;
        let to_copy = buf.len().min(n);
        buf[..to_copy].copy_from_slice(&data[..to_copy]);

        // Move the buffer into the cache instead of copying the entire range.
        *self.read_buffer.write().unwrap() = Some(ReadBuffer {
            data,
            start_offset: self.position,
        });
        self.position += to_copy as i64;

        Ok(to_copy)
    }
}

impl Seek for HttpFileReader {
    fn seek(&mut self, pos: SeekFrom) -> IoResult<u64> {
        let new_position = match pos {
            SeekFrom::Start(offset) => offset as i64,
            SeekFrom::Current(offset) => self.position + offset,
            SeekFrom::End(offset) => self.file_size + offset,
        };

        if new_position < 0 {
            return Err(IoError::new(
                ErrorKind::InvalidInput,
                format!("seek before start: {} < 0", new_position),
            ));
        }

        if new_position > self.file_size {
            return Err(IoError::new(
                ErrorKind::InvalidInput,
                format!("seek beyond end: {} > {}", new_position, self.file_size),
            ));
        }

        self.position = new_position;

        // Note: We don't invalidate the shared buffer on seek
        // Multiple readers may be seeking around, and the buffer can serve them all

        Ok(self.position as u64)
    }
}

impl Length for HttpFileReader {
    fn len(&self) -> u64 {
        self.file_size as u64
    }
}

impl ChunkReader for HttpFileReader {
    type T = HttpFileReader;

    fn get_read(&self, start: u64) -> ParquetResult<Self::T> {
        let mut reader = self.new_with_shared();
        reader
            .seek(SeekFrom::Start(start))
            .map_err(|e| parquet::errors::ParquetError::External(Box::new(e)))?;
        Ok(reader)
    }

    fn get_bytes(&self, start: u64, length: usize) -> ParquetResult<Bytes> {
        // Direct read at offset - no caching, no prefetching
        // This matches Go's simple approach
        let mut buf = vec![0u8; length];
        let n = self
            .read_at(&mut buf, start as i64)
            .map_err(|e| parquet::errors::ParquetError::External(Box::new(e)))?;

        buf.truncate(n);
        Ok(Bytes::from(buf))
    }
}
