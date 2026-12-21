use arrow_rs_wrapper::register_http_reader;
use std::cell::Cell;
use std::ffi::{c_char, CStr};

thread_local! {
    pub static REQUESTS: Cell<usize> = const { Cell::new(0) };
}

// Simulate the host's range callback with a local file. HTTP behavior is
// exercised with a real server in the Go FFI package.
pub fn mock_http_file(path: &str) -> String {
    // SAFETY: read_range is a static function with no shared mutable state.
    unsafe { register_http_reader(read_range) };
    format!("http://test/{path}")
}

unsafe extern "C" fn read_range(
    url: *const c_char,
    offset: i64,
    dst: *mut u8,
    len: usize,
    error: *mut u8,
    error_len: usize,
) -> i64 {
    REQUESTS.set(REQUESTS.get() + 1);
    let url = unsafe { CStr::from_ptr(url) }.to_str().unwrap();
    let path = url.strip_prefix("http://test/").unwrap();
    let Ok(contents) = std::fs::read(path) else {
        let message = b"missing file";
        let buf = unsafe { std::slice::from_raw_parts_mut(error, error_len) };
        buf[..message.len()].copy_from_slice(message);
        return -1;
    };
    if len == 0 {
        return contents.len() as i64;
    }
    let offset = offset as usize;
    let buf = unsafe { std::slice::from_raw_parts_mut(dst, len) };
    buf.copy_from_slice(&contents[offset..offset + len]);
    len as i64
}
