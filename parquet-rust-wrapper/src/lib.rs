use std::ffi::{c_char, CStr, CString};
use std::fs::File;
use parquet::arrow::arrow_reader::{
    ParquetRecordBatchReader,
    ParquetRecordBatchReaderBuilder,
};
use parquet::arrow::ProjectionMask;
use arrow_array::cast::AsArray;
use arrow_array::{downcast_primitive_array, Array, RecordBatch};
use arrow_array::types::{Float32Type, Float64Type};
use arrow_buffer::ArrowNativeType;
use arrow_schema::DataType;

mod httpfile;
pub mod serialize;
pub use httpfile::{register_http_reader, HttpFileReader};

const STEP_COLUMN_NAME: &str = "_step";

/// ReaderHandles is used to maintain the state of a parquet reader.
pub struct ReaderHandle {
    reader: ParquetRecordBatchReader, // The arrow reader of the parquet file

    column_names: Option<Vec<String>>, // The column names to read from the parquet file
    current_batch_row_offset: usize, // The row offset within the current batch
    current_batch: Option<RecordBatch>, // The current record batch being read
    file_path: String,            // The file path of the parquet file
    last_step_returned: i64,      // Track the last step value we returned
    reader_exhausted: bool,       // Track if reader reached end of file
}

/// Create a new parquet reader with optional column selection
///
/// Returns a pointer to a ReaderHandle on success, or null on failure.
/// On failure, if `out_error` is non-null, it will be set to a JSON-encoded
/// error string that must be freed with `free_string`.
///
/// # Safety
///
/// This function is unsafe because it dereferences raw pointers
#[no_mangle]
pub unsafe extern "C" fn create_reader(
    file_path_or_url: *const c_char,
    column_names: *const *const c_char,
    num_columns: usize,
    out_error: *mut *mut c_char,
) -> *mut ReaderHandle {
    // Convert the file path from C string to Rust string
    let file_path_cstr = unsafe { CStr::from_ptr(file_path_or_url) };
    let file_path_str = match file_path_cstr.to_str() {
        Ok(s) => s,
        Err(e) => {
            *out_error = error_to_c_string(&e.to_string());
            return std::ptr::null_mut();
        }
    };

    // Convert column names from C strings to Rust strings
    let col_names = if num_columns > 0 && !column_names.is_null() {
        let mut names = Vec::with_capacity(num_columns);
        for i in 0..num_columns {
            let col_name_ptr = unsafe { *column_names.add(i) };
            if col_name_ptr.is_null() {
                *out_error = error_to_c_string("Null column name pointer provided");
                return std::ptr::null_mut();
            }
            let col_name_cstr = unsafe { CStr::from_ptr(col_name_ptr) };
            match col_name_cstr.to_str() {
                Ok(s) => names.push(s.to_string()),
                Err(e) => {
                    *out_error = error_to_c_string(&e.to_string());
                    return std::ptr::null_mut();
                }
            }
        }
        Some(names)
    } else {
        None
    };

    // Create the reader
    match create_reader_internal(file_path_str, col_names.as_deref()) {
        Ok(handle) => Box::into_raw(Box::new(handle)),
        Err(e) => {
            *out_error = error_to_c_string(&e);
            std::ptr::null_mut()
        }
    }
}

fn create_reader_internal(
    file_path: &str,
    column_names: Option<&[String]>,
) -> Result<ReaderHandle, String> {
    // Check if it's a URL or local file
    let is_url = file_path.starts_with("http://") || file_path.starts_with("https://");

    let reader = if is_url {
        // HTTP reader
        let http_reader = HttpFileReader::new(file_path.to_string())
            .map_err(|e| format!("Failed to create HTTP reader: {}", e))?;

        let builder = ParquetRecordBatchReaderBuilder::try_new(http_reader)
            .map_err(|e| format!("Failed to create parquet reader builder: {}", e))?;

        // Log schema information
        let schema = builder.schema();

        // Build projection mask from column names
        let projection = if let Some(names) = column_names {
            // Find column indices by name
            let mut indices = Vec::new();
            for name in names {
                if let Ok(idx) = schema.index_of(name) {
                    indices.push(idx);
                }
            }

            if indices.is_empty() {
                return Err(format!("None of the requested columns were found in the schema"));
            }

            ProjectionMask::roots(builder.parquet_schema(), indices.into_iter())
        } else {
            ProjectionMask::all()
        };

        builder
            .with_projection(projection)
            .with_batch_size(65536)
            .build()
            .map_err(|e| format!("Failed to build record batch reader: {}", e))?
    } else {
        // Local file reader
        let file = File::open(file_path).map_err(|e| format!("Failed to open file: {}", e))?;

        let builder = ParquetRecordBatchReaderBuilder::try_new(file)
            .map_err(|e| format!("Failed to create parquet reader builder: {}", e))?;

        let schema = builder.schema();

        // Build projection mask from column names
        let projection = if let Some(names) = column_names {
            let mut indices = Vec::new();
            for name in names {
                if let Ok(idx) = schema.index_of(name) {
                    indices.push(idx);
                }
            }
            if indices.is_empty() {
                return Err(format!("None of the requested columns were found in the schema"));
            }
            ProjectionMask::roots(builder.parquet_schema(), indices.into_iter())
        } else {
            ProjectionMask::all()
        };

        builder
            .with_projection(projection)
            .with_batch_size(65536)
            .build()
            .map_err(|e| format!("Failed to build record batch reader: {}", e))?
    };

    let handle = ReaderHandle {
        reader,
        current_batch: None,
        current_batch_row_offset: 0,
        file_path: file_path.to_string(),
        column_names: column_names.map(|names| names.to_vec()),
        last_step_returned: -1,
        reader_exhausted: false,
    };

    Ok(handle)
}

impl ReaderHandle {
    /// Recreate the reader from the stored file path
    /// This is necessary because ParquetRecordBatchReader is an iterator that gets exhausted
    fn recreate_reader(&mut self) -> Result<(), String> {
        // Recreate using stored column names for proper projection
        let new_reader = create_reader_internal(
            &self.file_path,
            self.column_names.as_deref(),
        )?;

        self.reader = new_reader.reader;
        self.last_step_returned = -1;
        self.reader_exhausted = false;
        self.current_batch = None;
        self.current_batch_row_offset = 0;

        Ok(())
    }
}

/// FFI-compatible struct for returning scan results.
/// This struct is passed by pointer from Go, and Rust fills it in.
#[repr(C)]
pub struct StepScanResult {
    pub vec_ptr: usize,           // Pointer to Vec<u8> for cleanup
    pub data_ptr: usize,          // Pointer to serialized buffer data
    pub data_len: u64,            // Length of serialized buffer (in bytes)
    pub num_rows_returned: u64,   // Total rows in result
}

/// Scan all records in a reader and return only those with step values between minStep and maxStep
///
/// If the reader is exhausted, or the last step the reader read is less than the min step,
/// the reader will be recreated internally to allow scanning records which have already been read.
///
/// Parameters:
/// - reader_ptr: Pointer to ReaderHandle
/// - min_step: Minimum step value (inclusive)
/// - max_step: Maximum step value (exclusive)
/// - out_result: resulting pointer to StepScanResult struct to fill.
///     This must be created by the caller and cannot be null.
///
/// Returns a C string error message on failure (must be freed with free_string)
///
/// # Safety
///
/// This function is unsafe because it:
/// - Dereferences raw pointers
/// - out_result must point to valid memory
/// - Returns a buffer that must be freed by caller using free_buffer
#[no_mangle]
pub unsafe extern "C" fn reader_scan_step_range(
    reader_ptr: *mut ReaderHandle,
    min_step: i64,
    max_step: i64,
    out_result: *mut StepScanResult,
) -> *const c_char {
    if reader_ptr.is_null() {
        return error_to_c_string("Null reader pointer provided");
    }
    if out_result.is_null() {
        return error_to_c_string("Null out result pointer provided");
    }

    let handle = unsafe { &mut *reader_ptr };

    // Only recreate the reader if:
    // 1. We're going backwards (min_step <= last_step_returned)
    // 2. The reader was exhausted in a previous call
    // Otherwise, continue from where we left off
    let needs_recreation = min_step <= handle.last_step_returned || handle.reader_exhausted;
    if needs_recreation {
        if let Err(e) = handle.recreate_reader() {
            return error_to_c_string(&format!("Failed to recreate reader: {}", e));
        }
    }

    let expected_rows = max_step.saturating_sub(min_step).max(0) as usize;
    let mut writer = serialize::RowWriter::new(expected_rows);
    let mut actual_max_step_returned: Option<i64> = None;
    'batches: loop {
        let batch = if let Some(batch) = handle.current_batch.as_ref() {
            batch
        } else {
            match handle.reader.next() {
                Some(Ok(batch)) => {
                    handle.current_batch_row_offset = 0;
                    handle.current_batch.insert(batch)
                }
                Some(Err(e)) => {
                    return error_to_c_string(&format!("Failed to read batch: {}", e));
                }
                None => {
                    handle.reader_exhausted = true;
                    break;
                }
            }
        };
        let step_col_idx = match batch.schema_ref().index_of(STEP_COLUMN_NAME) {
            Ok(idx) => idx,
            Err(_) => {
                return error_to_c_string(&format!(
                    "Step column '{}' not found in schema",
                    STEP_COLUMN_NAME
                ));
            }
        };
        let step_column = batch.column(step_col_idx);

        let read_step = match step_reader(step_column.data_type()) {
            Ok(read_step) => read_step,
            Err(e) => return error_to_c_string(&e),
        };
        for i in handle.current_batch_row_offset..batch.num_rows() {
            if step_column.is_null(i) {
                continue;
            }
            let Some(step) = read_step(step_column, i) else {
                continue;
            };
            // Steps are monotonically increasing. Resume at this row on the next call.
            if step >= max_step {
                handle.current_batch_row_offset = i;
                break 'batches;
            }
            if step >= min_step {
                if let Err(e) = writer.push(batch, i) {
                    return error_to_c_string(&format!("Failed to serialize data: {}", e));
                }
                actual_max_step_returned =
                    Some(actual_max_step_returned.map_or(step, |v| v.max(step)));
            }
        }
        handle.current_batch = None;
        handle.current_batch_row_offset = 0;
    }
    let (buffer, total_rows_returned) = writer.finish();

    // If no rows were found, return empty result
    if total_rows_returned == 0 {
        unsafe {
            (*out_result).vec_ptr = 0;
            (*out_result).data_ptr = 0;
            (*out_result).data_len = 0;
            (*out_result).num_rows_returned = 0;
        }
        return std::ptr::null();
    }

    // Update the last step returned to the actual max step value we returned
    // This allows the next query to continue from where we left off
    if let Some(actual_max) = actual_max_step_returned {
        handle.last_step_returned = actual_max;
    }

    // Convert the buffer to a boxed pointer
    // This allows us to return the pointer to the buffer to the caller
    let data_len = buffer.len();
    let boxed_buffer = Box::new(buffer);
    let buffer_ptr = Box::into_raw(boxed_buffer);

    // Get pointer to the actual data inside the Vec
    let vec_ref = unsafe { &*buffer_ptr };
    let data_ptr = vec_ref.as_ptr();

    // Set the result output
    unsafe {
        (*out_result).vec_ptr = buffer_ptr as usize;
        (*out_result).data_ptr = data_ptr as usize;
        (*out_result).data_len = data_len as u64;
        (*out_result).num_rows_returned = total_rows_returned as u64;
    }
    std::ptr::null()
}

/// Free a buffer allocated by Rust.
///
/// # Safety
///
/// This function is unsafe because it:
/// - Takes ownership of a raw pointer to a Vec<u8>
/// - Must only be called with pointers returned from reader_scan_step_range
/// - Must only be called once per pointer
#[no_mangle]
pub unsafe extern "C" fn free_buffer(buffer_ptr: *mut Vec<u8>) {
    if !buffer_ptr.is_null() {
        let _ = Box::from_raw(buffer_ptr);
    }
}


/// Free a string allocated by Rust
///
/// # Safety
///
/// This function is unsafe because it:
/// - Takes ownership of a raw pointer
/// - Must only be called with pointers returned from this library
/// - Must only be called once per pointer
#[no_mangle]
pub unsafe extern "C" fn free_string(s: *mut c_char) {
    if !s.is_null() {
        let _ = CString::from_raw(s);
    }
}


/// Free a reader handle
///
/// # Safety
///
/// This function is unsafe because it:
/// - Takes ownership of a raw pointer
/// - Must only be called with pointers returned from create_reader
/// - Must only be called once per pointer
#[no_mangle]
pub unsafe extern "C" fn free_reader(reader_ptr: *mut ReaderHandle) {
    if !reader_ptr.is_null() {
        let _ = Box::from_raw(reader_ptr);
    }
}

fn error_to_c_string(error: &str) -> *mut c_char {
    let error_json = format!(r#"{{"error":"{}"}}"#, error.replace('"', "\\\""));
    match CString::new(error_json) {
        Ok(cstring) => cstring.into_raw(),
        Err(e) => {
            eprintln!("Failed to create error CString: {}", e);
            std::ptr::null_mut()
        }
    }
}

type ReadStep = fn(&dyn Array, usize) -> Option<i64>;

fn step_reader(data_type: &DataType) -> Result<ReadStep, String> {
    let value: ReadStep = match data_type {
        DataType::Float64 => |a, i| float_step(a.as_primitive::<Float64Type>().value(i)),
        DataType::Float32 => |a, i| float_step(a.as_primitive::<Float32Type>().value(i) as f64),
        t if t.is_integer() => |a, i| downcast_primitive_array!(a => a.value(i).to_i64(), _ => None),
        t => return Err(format!("unsupported '{}' column type {:?}", STEP_COLUMN_NAME, t)),
    };

    Ok(value)
}

/// Truncates like arrow's cast to Int64, with None for NaN and out-of-range values.
fn float_step(v: f64) -> Option<i64> {
    let t = v.trunc();
    (t >= i64::MIN as f64 && t < i64::MAX as f64).then_some(t as i64)
}
