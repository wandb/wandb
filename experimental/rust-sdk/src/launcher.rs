//! Launches the wandb-core service process and discovers its address.

use std::path::{Path, PathBuf};
use std::process::{Child, Command, Stdio};
use std::time::{Duration, Instant};

use crate::error::{Error, Result};

/// How long to wait for wandb-core to write its port file.
const SERVICE_WAIT: Duration = Duration::from_secs(30);

/// How often to re-read the port file while waiting.
const POLL_INTERVAL: Duration = Duration::from_millis(20);

/// An address that wandb-core listens on.
#[derive(Clone, Debug, PartialEq, Eq)]
pub(crate) enum Transport {
    /// A Unix domain socket path.
    #[cfg(unix)]
    Unix(PathBuf),
    /// A TCP port on localhost.
    Tcp(u16),
}

/// A wandb-core process owned by this SDK.
#[derive(Debug)]
pub(crate) struct CoreProcess {
    child: Child,
    // Windows keeps a running executable open until the child exits.
    _directory: tempfile::TempDir,
    pub transport: Transport,
}

fn service_directory() -> std::io::Result<tempfile::TempDir> {
    let mut builder = tempfile::Builder::new();
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        builder.permissions(std::fs::Permissions::from_mode(0o700));
    }
    builder.prefix("wandb-rs-").tempdir()
}

fn unpack_services(directory: &Path) -> Result<PathBuf> {
    let (core, symon) = BUNDLED_SERVICES.ok_or_else(|| {
        Error::Service(
            "this build has no bundled wandb-core. Set WANDB_CORE_PATH to the executable".into(),
        )
    })?;
    // Core locates its monitor relative to its own executable.
    write_executable(directory, "wandb-symon", symon)?;
    write_executable(directory, "wandb-core", core)
}

fn write_executable(directory: &Path, name: &str, binary: &[u8]) -> Result<PathBuf> {
    use std::io::Write;

    let path = directory.join(format!("{name}{}", std::env::consts::EXE_SUFFIX));
    let mut options = std::fs::File::options();
    #[cfg(unix)]
    {
        use std::os::unix::fs::OpenOptionsExt;
        options.mode(0o700);
    }
    options
        .write(true)
        .create_new(true)
        .open(&path)?
        .write_all(binary)?;
    Ok(path)
}

// Only the selected target's dependency provides the wandb_core library.
cfg_if::cfg_if! {
    if #[cfg(all(
        feature = "bundled-core",
        any(target_arch = "x86_64", target_arch = "aarch64"),
        any(target_os = "macos", target_os = "windows", all(target_os = "linux", target_env = "gnu"))
    ))] {
        const BUNDLED_SERVICES: Option<(&[u8], &[u8])> =
            Some((wandb_core::BINARY, wandb_core::SYMON));
    } else {
        const BUNDLED_SERVICES: Option<(&[u8], &[u8])> = None;
    }
}

impl CoreProcess {
    /// Starts wandb-core and waits for it to announce its address.
    ///
    /// A nonempty `WANDB_CORE_PATH` overrides the bundled executable.
    pub fn launch() -> Result<CoreProcess> {
        let directory = service_directory()?;
        let program = match crate::settings::env_path("WANDB_CORE_PATH") {
            Some(path) => path,
            None => unpack_services(directory.path())?,
        };
        let pid = std::process::id();
        let port_file = directory.path().join("port.txt");

        let mut command = Command::new(&program);
        command
            .arg("--port-filename")
            .arg(&port_file)
            .arg("--pid")
            .arg(pid.to_string())
            .stdin(Stdio::null());
        // The Rust std library has no Unix socket support on Windows.
        if cfg!(windows) {
            command.arg("--listen-on-localhost");
        }

        let mut child = command.spawn().map_err(|e| {
            Error::Service(format!(
                "failed to start {}: {e}. Set WANDB_CORE_PATH to the wandb-core executable",
                program.display()
            ))
        })?;
        match wait_for_port_file(&mut child, &port_file) {
            Ok(transport) => Ok(CoreProcess {
                child,
                transport,
                _directory: directory,
            }),
            Err(e) => {
                let _ = child.kill();
                let _ = child.wait();
                Err(e)
            }
        }
    }

    /// Waits for the process to exit. Drop kills it on timeout.
    pub fn join(&mut self, timeout: Duration) -> Result<()> {
        let deadline = Instant::now() + timeout;
        while Instant::now() < deadline {
            if self.child.try_wait()?.is_some() {
                return Ok(());
            }
            std::thread::sleep(POLL_INTERVAL);
        }
        Err(Error::Timeout(timeout))
    }
}

impl Drop for CoreProcess {
    fn drop(&mut self) {
        // Kill the process if it is still running; the normal path is a
        // teardown request followed by `join`.
        if matches!(self.child.try_wait(), Ok(None)) {
            let _ = self.child.kill();
            let _ = self.child.wait();
        }
    }
}

/// Polls the port file until wandb-core finishes writing it.
fn wait_for_port_file(child: &mut Child, port_file: &Path) -> Result<Transport> {
    let deadline = Instant::now() + SERVICE_WAIT;
    while Instant::now() < deadline {
        if let Some(status) = child.try_wait()? {
            return Err(Error::Service(format!(
                "wandb-core exited before becoming ready: {status}"
            )));
        }
        if let Ok(contents) = std::fs::read_to_string(port_file)
            && let Some(transport) = parse_port_file(&contents)
        {
            return Ok(transport);
        }
        std::thread::sleep(POLL_INTERVAL);
    }
    Err(Error::Service(format!(
        "timed out after {SERVICE_WAIT:?} waiting for wandb-core to start"
    )))
}

/// Parses the port file written by wandb-core.
///
/// The file lists addresses as `unix=<path>` and `sock=<port>` lines and is
/// complete once the last line is `EOF`. Returns `None` if the file is
/// incomplete. Unix domain sockets are preferred where supported.
fn parse_port_file(contents: &str) -> Option<Transport> {
    let lines: Vec<&str> = contents.lines().collect();
    if lines.last() != Some(&"EOF") {
        return None;
    }
    let mut tcp = None;
    for line in lines {
        #[cfg(unix)]
        if let Some(path) = line.strip_prefix("unix=") {
            return Some(Transport::Unix(PathBuf::from(path)));
        }
        if let Some(port) = line.strip_prefix("sock=") {
            tcp = port.parse().ok().map(Transport::Tcp);
        }
    }
    tcp
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn bundled_core_has_an_executable_monitor_beside_it() -> Result<()> {
        if BUNDLED_SERVICES.is_none() {
            return Ok(());
        }
        let directory = service_directory()?;
        let core = unpack_services(directory.path())?;
        let monitor = core.with_file_name(format!("wandb-symon{}", std::env::consts::EXE_SUFFIX));
        let version = Command::new(monitor).arg("--version").output()?;
        assert!(version.status.success());
        assert!(version.stdout.starts_with(b"wandb-symon "));
        Ok(())
    }

    #[test]
    fn parse_port_file_incomplete() {
        assert_eq!(parse_port_file(""), None);
        assert_eq!(parse_port_file("unix=/tmp/sock\n"), None);
    }

    #[cfg(unix)]
    #[test]
    fn parse_port_file_prefers_unix() {
        assert_eq!(
            parse_port_file("unix=/tmp/sock\nsock=8080\nEOF"),
            Some(Transport::Unix(PathBuf::from("/tmp/sock")))
        );
    }

    #[test]
    fn parse_port_file_tcp_only() {
        assert_eq!(
            parse_port_file("sock=8080\nEOF"),
            Some(Transport::Tcp(8080))
        );
        assert_eq!(parse_port_file("sock=notaport\nEOF"), None);
    }
}
