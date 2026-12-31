//! Session and run settings, including credential resolution.

use std::path::{Path, PathBuf};
use std::time::{Duration, SystemTime, UNIX_EPOCH};
use std::{env, fmt, fs};

use http::Uri;
use percent_encoding::{AsciiSet, NON_ALPHANUMERIC, utf8_percent_encode};

use crate::credential_file;
use crate::netrc::parse_netrc;
use crate::run::{FINISH_TIMEOUT, INIT_TIMEOUT};
use crate::{Error, Fields, Result, wandb_internal as pb};

/// The default W&B server URL.
pub const DEFAULT_BASE_URL: &str = "https://api.forge.coreweave.com";

/// Where run data is sent.
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
#[non_exhaustive]
pub enum Mode {
    /// Stream data to the W&B server as the run progresses.
    #[default]
    Online,
    /// Write data to disk only; upload later with `wandb sync`.
    Offline,
}

impl std::str::FromStr for Mode {
    type Err = Error;

    fn from_str(value: &str) -> Result<Self> {
        match value {
            "online" => Ok(Self::Online),
            // "dryrun" is the legacy name for offline mode.
            "offline" | "dryrun" => Ok(Self::Offline),
            _ => Err(Error::InvalidInput(
                "unsupported WANDB_MODE, expected online or offline".into(),
            )),
        }
    }
}

/// Settings for a single W&B run.
///
/// Every field is optional. An unset field falls back to the corresponding
/// `WANDB_*` environment variable when available, then to a default.
///
/// ```no_run
/// let settings = wandb::Settings::for_project("my-project")
///     .with_mode(wandb::Mode::Offline)
///     .with_config(("batch_size", 64));
/// ```
#[derive(Clone, Default)]
pub struct Settings {
    /// W&B API key.
    ///
    /// Falls back to `WANDB_API_KEY`, then to the entry for the W&B server
    /// host in the netrc file (`NETRC` or `~/.netrc`), where `wandb login`
    /// stores keys, then to a matching key in the global W&B settings file.
    /// Providing either credential directly overrides both environment variables.
    pub api_key: Option<String>,

    /// URL of the W&B server. Falls back to `WANDB_BASE_URL`, then to
    /// `https://api.forge.coreweave.com`.
    pub base_url: Option<String>,

    /// Initial run configuration as a JSON object. Use [`crate::Run::update_config`]
    /// to add or update keys after the run starts.
    pub config: Option<crate::Value>,

    /// Token cache for identity federation and browser logins.
    /// Falls back to `WANDB_CREDENTIALS_FILE`, then to `~/.config/wandb/credentials.json`.
    /// A browser login is scoped to the exact server URL and used when no key
    /// or identity token is configured.
    pub credentials_file: Option<PathBuf>,

    /// Entity (user or team) that owns the run. Falls back to
    /// `WANDB_ENTITY`, then to the server-side default entity.
    pub entity: Option<String>,

    /// File containing a JWT identity token for authentication via identity
    /// federation. Falls back to `WANDB_IDENTITY_TOKEN_FILE`. Configure
    /// either a key or an identity token file at each level.
    pub identity_token_file: Option<PathBuf>,

    /// Whether to stream data to the server or store it locally.
    /// Falls back to `WANDB_MODE` (`"online"` or `"offline"`).
    pub mode: Option<Mode>,

    /// Project the run belongs to. Falls back to `WANDB_PROJECT`, then to
    /// `"uncategorized"`.
    pub project: Option<String>,

    /// Directory to store run data in (a `wandb` subdirectory is created).
    /// Falls back to `WANDB_DIR`, then to the current directory.
    pub root_dir: Option<PathBuf>,

    /// ID for the run. Falls back to `WANDB_RUN_ID`, then to a random ID.
    pub run_id: Option<String>,

    /// Display name for the run. Falls back to `WANDB_NAME`, then to a
    /// server-generated name.
    pub run_name: Option<String>,

    /// Collect CPU, memory, disk, network and available accelerator metrics.
    /// Defaults to true. Set `WANDB_X_DISABLE_STATS=true` to opt out.
    /// `WANDB_X_DISABLE_MACHINE_INFO=true` disables monitoring for all runs.
    pub system_metrics: Option<bool>,

    /// Time between system samples. Defaults to 15 seconds. The minimum
    /// interval is 100 ms. `WANDB_X_STATS_SAMPLING_INTERVAL` uses seconds.
    pub system_metrics_interval: Option<Duration>,

    /// Tags for the run. Falls back to `WANDB_TAGS` (comma-separated).
    pub run_tags: Option<Vec<String>>,
}

impl fmt::Debug for Settings {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        // Credentials and unvalidated URLs can contain secrets.
        f.debug_struct("Settings")
            .field("mode", &self.mode)
            .field("entity", &self.entity)
            .field("project", &self.project)
            .field("run_id", &self.run_id)
            .finish_non_exhaustive()
    }
}

impl Settings {
    /// Selects a project and resolves all other settings as usual.
    #[must_use]
    pub fn for_project(project: impl Into<String>) -> Self {
        Self {
            project: Some(project.into()),
            ..Self::default()
        }
    }

    /// Sets the run mode, overriding `WANDB_MODE`.
    #[must_use]
    pub fn with_mode(mut self, mode: Mode) -> Self {
        self.mode = Some(mode);
        self
    }

    /// Replaces the initial configuration. See [`crate::Run::update_config`]
    /// to update individual fields after starting the run.
    #[must_use]
    pub fn with_config(mut self, config: impl Into<Fields>) -> Self {
        self.config = Some(config.into().0);
        self
    }

    /// Enables or disables automatic system monitoring for this run.
    #[must_use]
    pub fn with_system_metrics(mut self, enabled: bool) -> Self {
        self.system_metrics = Some(enabled);
        self
    }

    /// Sets the interval between system samples. See [`Self::system_metrics_interval`].
    #[must_use]
    pub fn with_system_metrics_interval(mut self, interval: Duration) -> Self {
        self.system_metrics_interval = Some(interval);
        self
    }

    fn sampling_interval(&self) -> Result<Option<Duration>> {
        let enabled = match self.system_metrics {
            Some(enabled) => enabled,
            None => !disabled_by_env("STATS")?,
        };
        if !enabled || disabled_by_env("MACHINE_INFO")? {
            return Ok(None);
        }
        let interval = if let Some(interval) = self.system_metrics_interval {
            interval
        } else if let Some(value) = env_text("WANDB_X_STATS_SAMPLING_INTERVAL")?
            .or(env_text("WANDB__STATS_SAMPLING_INTERVAL")?)
        {
            value
                .parse()
                .ok()
                .and_then(|v| Duration::try_from_secs_f64(v).ok())
                .ok_or_else(|| Error::InvalidInput("invalid system metrics interval".into()))?
        } else {
            Duration::from_secs(15)
        };
        // Core converts floating-point seconds to signed 64-bit nanoseconds.
        if interval < Duration::from_millis(100) {
            return Err(Error::InvalidInput(
                "system metrics interval must be at least 100 ms".into(),
            ));
        }
        if interval.as_secs_f64() >= Duration::from_nanos(i64::MAX.unsigned_abs()).as_secs_f64() {
            return Err(Error::InvalidInput(
                "system metrics interval is too large".into(),
            ));
        }
        Ok(Some(interval))
    }

    /// The resolved W&B server URL, without a trailing slash.
    ///
    /// # Errors
    /// Returns an error for an invalid API URL or an insecure cloud URL.
    pub fn base_url(&self) -> Result<String> {
        if let Some(url) = &self.base_url {
            return normalize_base_url(url);
        }
        normalize_base_url(
            env_text("WANDB_BASE_URL")?
                .as_deref()
                .unwrap_or(DEFAULT_BASE_URL),
        )
    }

    /// The resolved API key, or `None` if absent or using identity federation.
    ///
    /// # Errors
    /// Returns an error for conflicting credentials, an invalid URL or
    /// an unreadable credential file.
    pub fn api_key(&self) -> Result<Option<String>> {
        self.api_key_for(&self.base_url()?)
    }

    fn api_key_for(&self, base_url: &str) -> Result<Option<String>> {
        let key = if self.api_key.is_some() || self.identity_token_file.is_some() {
            self.api_key.clone()
        } else {
            env_text("WANDB_API_KEY")?.filter(|key| !key.is_empty())
        };
        match (key, self.identity_token_file()) {
            (Some(_), Some(_)) => Err(Error::InvalidInput(
                "configure either an API key or an identity token file, not both".into(),
            )),
            (Some(key), None) if key.trim().is_empty() || key.trim() != key => {
                Err(Error::InvalidInput("invalid W&B API key".into()))
            }
            (Some(key), None) => Ok(Some(key)),
            (None, Some(_)) => Ok(None),
            (None, None) => stored_api_key(base_url),
        }
    }

    /// The resolved identity token file, if any.
    #[must_use]
    pub fn identity_token_file(&self) -> Option<PathBuf> {
        if self.api_key.is_some() || self.identity_token_file.is_some() {
            self.identity_token_file.clone()
        } else {
            env_path("WANDB_IDENTITY_TOKEN_FILE")
        }
    }

    /// The shared credentials file used by the Python SDK and `wandb-core`.
    ///
    /// # Errors
    /// Returns an error if the path is invalid or no home directory or
    /// explicit cache path is available.
    pub fn credentials_file(&self) -> Result<PathBuf> {
        self.cache_path()?.ok_or_else(|| {
            Error::InvalidInput(
                "no home directory, set WANDB_CREDENTIALS_FILE to cache access tokens".into(),
            )
        })
    }

    fn cache_path(&self) -> Result<Option<PathBuf>> {
        let Some(path) = self
            .credentials_file
            .clone()
            .or_else(|| env_path("WANDB_CREDENTIALS_FILE"))
            .or_else(|| home_dir().map(|home| home.join(".config/wandb/credentials.json")))
        else {
            return Ok(None);
        };
        if path.file_name().is_none() || path.is_dir() {
            return Err(Error::InvalidInput(
                "expected a credentials file path".into(),
            ));
        }
        Ok(Some(std::path::absolute(path)?))
    }

    /// Checks for configured credentials without contacting the server.
    ///
    /// Use [`crate::Session::authenticate`] to verify them with the server.
    ///
    /// # Errors
    /// Returns an error for conflicting credentials, an invalid credential
    /// file or an insecure server URL.
    pub fn has_credentials(&self) -> Result<bool> {
        Ok(Credentials::find(self, &self.base_url()?)?.is_some())
    }

    pub(crate) fn auth_proto(&self) -> Result<pb::Settings> {
        let base_url = self.base_url()?;
        let credentials = Credentials::resolve(self, &base_url)?;
        let mut proto = pb::Settings {
            base_url: Some(base_url),
            ..Default::default()
        };
        credentials.apply(&mut proto)?;
        credentials.prepare_cache()?;
        Ok(proto)
    }

    /// The resolved mode.
    ///
    /// # Errors
    /// Returns an error if `WANDB_MODE` specifies an unsupported mode.
    pub fn mode(&self) -> Result<Mode> {
        if let Some(mode) = self.mode {
            return Ok(mode);
        }
        env_text("WANDB_MODE")?
            .as_deref()
            .unwrap_or("online")
            .parse()
    }

    fn entity(&self) -> String {
        self.entity
            .clone()
            .or_else(|| env_nonempty("WANDB_ENTITY"))
            .unwrap_or_default()
    }

    fn project(&self) -> Result<String> {
        let project = self
            .project
            .clone()
            .or_else(|| env_nonempty("WANDB_PROJECT"))
            .unwrap_or_else(|| "uncategorized".to_string());
        if project.trim().is_empty()
            || project.chars().count() > 128
            || project.contains(['/', '\\', '#', '?', '%', ':'])
            || project.contains(char::is_control)
        {
            return Err(Error::InvalidInput("invalid W&B project name (expected 1–128 characters without /, backslash, #, ?, % or :)".into()));
        }
        Ok(project)
    }

    fn run_id(&self) -> Result<String> {
        let id = match &self.run_id {
            Some(id) => id.clone(),
            None => env_text("WANDB_RUN_ID")?.unwrap_or_else(|| crate::generate_id(8)),
        };
        // Run IDs appear in filenames on both Unix and Windows.
        if id.is_empty()
            || id.trim() != id
            || matches!(id.as_str(), "." | "..")
            || id.contains([':', ';', ',', '#', '?', '/', '\\', '\''])
            || id.contains(char::is_control)
        {
            return Err(Error::InvalidInput("invalid W&B run ID".into()));
        }
        Ok(id)
    }

    fn run_name(&self) -> String {
        self.run_name
            .clone()
            .or_else(|| env_nonempty("WANDB_NAME"))
            .unwrap_or_default()
    }

    fn run_tags(&self) -> Vec<String> {
        self.run_tags.clone().unwrap_or_else(|| {
            env_nonempty("WANDB_TAGS")
                .map(|tags| tags.split(',').map(|t| t.trim().to_string()).collect())
                .unwrap_or_default()
        })
    }

    fn root_dir(&self) -> PathBuf {
        self.root_dir
            .clone()
            .or_else(|| env_path("WANDB_DIR"))
            .unwrap_or_else(|| env::current_dir().unwrap_or_else(|_| PathBuf::from(".")))
    }
}

enum Credentials {
    ApiKey(String),
    IdentityToken { token: PathBuf, cache: PathBuf },
    BrowserLogin(PathBuf),
}

impl Credentials {
    fn resolve(settings: &Settings, base_url: &str) -> Result<Self> {
        Self::find(settings, base_url)?.ok_or_else(|| {
            Error::InvalidInput(
                "no W&B credentials found, log in or set WANDB_API_KEY or WANDB_IDENTITY_TOKEN_FILE".into(),
            )
        })
    }

    fn find(settings: &Settings, base_url: &str) -> Result<Option<Self>> {
        validate_token_url(base_url)?;
        if let Some(key) = settings.api_key_for(base_url)? {
            return Ok(Some(Self::ApiKey(key)));
        }
        if let Some(token) = settings.identity_token_file() {
            let token = std::path::absolute(token)?;
            // Core reads this file at startup and again when the token rotates.
            // Check access before starting the stream without retaining the JWT.
            let unreadable = |error| {
                Error::InvalidInput(format!("cannot read W&B identity token file ({error})"))
            };
            let metadata = token.metadata().map_err(unreadable)?;
            if !metadata.is_file() || metadata.len() == 0 {
                return Err(Error::InvalidInput(
                    "expected a nonempty identity token file".into(),
                ));
            }
            fs::File::open(&token).map_err(unreadable)?;
            let cache = settings.credentials_file()?;
            if cache == token {
                return Err(Error::InvalidInput(
                    "identity token and credential cache must be separate files".into(),
                ));
            }
            return Ok(Some(Self::IdentityToken { token, cache }));
        }
        if let Some(cache) = settings.cache_path()?
            && has_browser_login(&cache, base_url)?
        {
            return Ok(Some(Self::BrowserLogin(cache)));
        }
        Ok(None)
    }

    fn prepare_cache(&self) -> std::io::Result<()> {
        if let Self::IdentityToken { cache, .. } = self {
            credential_file::prepare_cache(cache)?;
        }
        Ok(())
    }

    fn apply(&self, proto: &mut pb::Settings) -> Result<()> {
        let path = |path: &Path| {
            path.to_str()
                .map(str::to_owned)
                .ok_or_else(|| Error::InvalidInput("credential paths must be valid UTF-8".into()))
        };
        match self {
            Self::ApiKey(key) => proto.api_key = Some(key.clone()),
            Self::IdentityToken { token, cache } => {
                proto.identity_token_file = Some(path(token)?);
                proto.credentials_file = Some(path(cache)?);
            }
            Self::BrowserLogin(cache) => proto.credentials_file = Some(path(cache)?),
        }
        Ok(())
    }
}

// Only core refreshes tokens. It looks for a nonempty refresh token under
// the exact URL, separate from identity federation's "credentials" map.
fn has_browser_login(cache: &Path, base_url: &str) -> Result<bool> {
    let Some(contents) = credential_file::read(cache)? else {
        return Ok(false);
    };
    let invalid = || Error::InvalidInput("invalid W&B credentials file".into());
    let contents: serde_json::Map<String, crate::Value> =
        serde_json::from_str(&contents).map_err(|_| invalid())?;
    let Some(logins) = contents.get("user_credentials") else {
        return Ok(false);
    };
    let Some(login) = logins.as_object().ok_or_else(invalid)?.get(base_url) else {
        return Ok(false);
    };
    if login["refresh_token"].as_str().is_none_or(str::is_empty) {
        return Err(invalid());
    }
    Ok(true)
}

pub(crate) fn validate_token_url(base_url: &str) -> Result<()> {
    let uri: Uri = base_url
        .parse()
        .map_err(|_| Error::InvalidInput("invalid W&B server URL".into()))?;
    if uri.scheme_str() == Some("https")
        || (uri.scheme_str() == Some("http") && matches!(uri.host(), Some("127.0.0.1" | "[::1]")))
    {
        Ok(())
    } else {
        Err(Error::InvalidInput(
            "authentication requires HTTPS or a loopback IP address".into(),
        ))
    }
}

/// Map a normalized API endpoint to its UI, as in Python's `api_to_app_url`.
pub(crate) fn app_url(base_url: &str) -> String {
    let Some((scheme, address)) = base_url.split_once("://") else {
        return base_url.to_owned();
    };
    // Only rewrite the hostname. A self-managed UI may have a port and prefix.
    match address.split(['/', ':']).next() {
        Some("api.forge.coreweave.com" | "api.wandb.ai") => {
            "https://forge.coreweave.com/wandb".into()
        }
        Some("api.qa.forge.coreweave.com" | "api.qa.wandb.ai") => {
            "https://qa.forge.coreweave.com/wandb".into()
        }
        _ => match address.strip_prefix("api.") {
            Some(rest) if rest.starts_with("wandb.") && !rest.starts_with("wandb.test") => {
                format!("{scheme}://{rest}")
            }
            Some(rest) => format!("{scheme}://app.{rest}"),
            None => base_url.to_owned(),
        },
    }
}

/// Settings for a single run, with all values resolved.
pub(crate) struct RunSettings {
    credentials: Option<Credentials>,
    pub base_url: String,
    pub entity: String,
    pub mode: Mode,
    pub project: String,
    pub run_id: String,
    pub run_name: String,
    pub run_tags: Vec<String>,
    pub start_time: SystemTime,
    pub timespec: String,
    sampling_interval: Option<Duration>,
    pub wandb_dir: PathBuf,
}

impl RunSettings {
    /// Resolves run settings from user settings and the environment.
    pub fn resolve(settings: &Settings) -> Result<Self> {
        let mode = settings.mode()?;
        let base_url = settings.base_url()?;
        let run_id = settings.run_id()?;
        let credentials = match mode {
            Mode::Offline => None,
            Mode::Online => Some(Credentials::resolve(settings, &base_url)?),
        };
        let start_time = SystemTime::now();
        Ok(Self {
            credentials,
            base_url,
            entity: settings.entity(),
            mode,
            project: settings.project()?,
            run_id,
            run_name: settings.run_name(),
            run_tags: settings.run_tags(),
            start_time,
            sampling_interval: settings.sampling_interval()?,
            timespec: chrono::DateTime::<chrono::Local>::from(start_time)
                .format("%Y%m%d_%H%M%S")
                .to_string(),
            wandb_dir: settings.root_dir().join("wandb"),
        })
    }

    pub fn offline(&self) -> bool {
        self.mode == Mode::Offline
    }

    fn run_mode(&self) -> &'static str {
        if self.offline() { "offline-run" } else { "run" }
    }

    pub fn sync_dir(&self) -> PathBuf {
        self.wandb_dir.join(format!(
            "{}-{}-{}",
            self.run_mode(),
            self.timespec,
            self.run_id
        ))
    }

    pub fn sync_file(&self) -> PathBuf {
        self.sync_dir().join(format!("run-{}.wandb", self.run_id))
    }

    pub fn files_dir(&self) -> PathBuf {
        self.sync_dir().join("files")
    }

    pub fn log_dir(&self) -> PathBuf {
        self.sync_dir().join("logs")
    }

    pub fn run_url(&self) -> String {
        // Keep the same unescaped run ID characters as Python's Settings.run_url.
        const SEGMENT: &AsciiSet = &NON_ALPHANUMERIC
            .remove(b'-')
            .remove(b'_')
            .remove(b'.')
            .remove(b'~');
        const ID: &AsciiSet = &SEGMENT
            .remove(b'=')
            .remove(b'+')
            .remove(b'&')
            .remove(b'$')
            .remove(b'@');
        format!(
            "{}/{}/{}/runs/{}",
            app_url(&self.base_url),
            utf8_percent_encode(&self.entity, SEGMENT),
            utf8_percent_encode(&self.project, SEGMENT),
            utf8_percent_encode(&self.run_id, ID)
        )
    }

    /// Creates the local directories that wandb-core writes run data to.
    pub fn create_dirs(&self) -> std::io::Result<()> {
        if let Some(credentials) = &self.credentials {
            credentials.prepare_cache()?;
        }
        fs::create_dir_all(&self.wandb_dir)?;
        // Never share a transaction log with a prior or concurrent run.
        fs::create_dir(self.sync_dir())?;
        fs::create_dir(self.files_dir())?;
        fs::create_dir(self.log_dir())
    }

    /// Converts to the settings proto sent to wandb-core.
    ///
    /// Fails if a path is not valid UTF-8, since the proto cannot represent
    /// it and wandb-core would operate on a different path than the SDK.
    pub fn to_proto(&self) -> Result<pb::Settings> {
        let path = |p: PathBuf| match p.into_os_string().into_string() {
            Ok(p) => Ok(Some(p)),
            Err(p) => Err(Error::InvalidInput(format!(
                "path is not valid UTF-8: {}",
                PathBuf::from(p).display()
            ))),
        };
        let start = self
            .start_time
            .duration_since(UNIX_EPOCH)
            .map_err(|_| Error::InvalidInput("run start time precedes the Unix epoch".into()))?;
        let mut proto = pb::Settings {
            base_url: Some(self.base_url.clone()),
            app_url: Some(app_url(&self.base_url)),
            entity: Some(self.entity.clone()),
            mode: Some(if self.offline() { "offline" } else { "online" }.to_string()),
            offline: Some(self.offline()),
            project: Some(self.project.clone()),
            x_start_time: Some(start.as_secs_f64()),
            init_timeout: Some(INIT_TIMEOUT.as_secs_f64()),
            finish_timeout: Some(FINISH_TIMEOUT.as_secs_f64()),
            x_history_value_encoding_json: Some(true),
            run_id: Some(self.run_id.clone()),
            run_mode: Some(self.run_mode().to_string()),
            run_name: Some(self.run_name.clone()),
            run_tags: Some(pb::ListStringValue {
                value: self.run_tags.clone(),
            }),
            timespec: Some(self.timespec.clone()),
            wandb_dir: path(self.wandb_dir.clone())?,
            sync_dir: path(self.sync_dir())?,
            sync_file: path(self.sync_file())?,
            log_dir: path(self.log_dir())?,
            log_internal: path(self.log_dir().join("debug-internal.log"))?,
            log_user: path(self.log_dir().join("debug.log"))?,
            // Collect samples without requesting a machine metadata snapshot.
            x_primary: Some(true),
            x_disable_stats: Some(self.sampling_interval.is_none()),
            x_disable_machine_info: Some(self.sampling_interval.is_none()),
            x_disable_meta: Some(true),
            // Features that require client-side support we don't implement:
            // console capture, code/git/requirements saving, W&B Launch jobs.
            console: Some("off".to_string()),
            disable_code: Some(true),
            disable_git: Some(true),
            disable_job_creation: Some(true),
            save_code: Some(false),
            x_save_requirements: Some(false),
            ..Default::default()
        };
        if let Some(interval) = self.sampling_interval {
            proto.x_stats_pid = Some(
                i32::try_from(std::process::id())
                    .map_err(|_| Error::InvalidInput("process ID does not fit in i32".into()))?,
            );
            proto.x_stats_sampling_interval = Some(interval.as_secs_f64());
            proto.x_stats_typed = Some(true);
            proto.x_stats_disk_paths = Some(pb::ListStringValue {
                value: vec!["/".into()],
            });
        }
        if let Some(credentials) = &self.credentials {
            credentials.apply(&mut proto)?;
        }
        Ok(proto)
    }
}

// Python accepts both the current X_ and legacy _ prefixes.
fn disabled_by_env(setting: &str) -> Result<bool> {
    let name = format!("WANDB_X_DISABLE_{setting}");
    let value = env_text(&name)?.or(env_text(&format!("WANDB__DISABLE_{setting}"))?);
    match value
        .as_deref()
        .unwrap_or("false")
        .trim()
        .to_ascii_lowercase()
        .as_str()
    {
        "true" | "yes" | "on" | "1" | "t" | "y" => Ok(true),
        "false" | "no" | "off" | "0" | "f" | "n" => Ok(false),
        _ => Err(Error::InvalidInput(format!("invalid boolean for {name}"))),
    }
}

/// Returns the value of the environment variable if it is set and non-empty.
fn env_nonempty(name: &str) -> Option<String> {
    env::var(name).ok().filter(|v| !v.is_empty())
}

// A malformed mode, address or credential must never select a fallback.
fn env_text(name: &str) -> Result<Option<String>> {
    match env::var(name) {
        Ok(value) => Ok(Some(value)),
        Err(env::VarError::NotPresent) => Ok(None),
        Err(_) => Err(Error::InvalidInput(format!("{name} must be UTF-8"))),
    }
}

pub(crate) fn env_path(name: &str) -> Option<PathBuf> {
    env::var_os(name)
        .filter(|v| !v.is_empty())
        .map(PathBuf::from)
}

pub(crate) fn home_dir() -> Option<PathBuf> {
    env_path("HOME")
        .or_else(|| env_path("USERPROFILE"))
        .filter(|home| home.is_absolute())
}

/// Normalize the Forge proxy endpoint like Python's wandb.sdk.lib.urls.
fn normalize_base_url(input: &str) -> Result<String> {
    // Never include the supplied URL in errors, since it may contain credentials.
    let invalid = || {
        Error::InvalidInput(
            "expected an HTTP(S) W&B API URL without credentials, query or fragment".into(),
        )
    };
    let uri: Uri = input.parse().map_err(|_| invalid())?;
    let scheme = uri.scheme_str().ok_or_else(invalid)?;
    let authority = uri.authority().ok_or_else(invalid)?;
    let host = authority.host().to_ascii_lowercase();
    if !matches!(scheme, "http" | "https")
        || host.is_empty()
        || authority.as_str().contains('@')
        || (authority.as_str() != authority.host() && authority.port().is_none())
        || input.contains(['?', '#', '\\'])
    {
        return Err(invalid());
    }
    let path = uri.path().trim_end_matches('/');
    match host.trim_end_matches('.') {
        "forge.coreweave.com" | "qa.forge.coreweave.com" => {
            if scheme != "https" || authority.port().is_some() || path != "/api/wandb" {
                return Err(Error::InvalidInput(
                    "use the HTTPS Forge API endpoint".into(),
                ));
            }
            Ok(format!("https://api.{host}"))
        }
        "api.forge.coreweave.com"
        | "api.qa.forge.coreweave.com"
        | "api.wandb.ai"
        | "api.qa.wandb.ai"
            if scheme != "https" =>
        {
            Err(Error::InvalidInput("W&B cloud requires HTTPS".into()))
        }
        "wandb.ai" | "app.wandb.ai" => Err(Error::InvalidInput(format!(
            "use {DEFAULT_BASE_URL} as the W&B API URL"
        ))),
        _ => Ok(format!(
            "{scheme}://{}{path}",
            authority.as_str().to_ascii_lowercase()
        )),
    }
}

fn stored_api_key(base_url: &str) -> Result<Option<String>> {
    if let Some(path) = crate::netrc::path()?
        && let Some(content) = credential_file::read(&path)?
        && let Some(key) = netrc_for_url(&content, base_url)
        && !key.is_empty()
    {
        return Ok(Some(key));
    }
    // Never select a host or load credentials from the current checkout.
    let dir =
        env_path("WANDB_CONFIG_DIR").or_else(|| home_dir().map(|home| home.join(".config/wandb")));
    let Some(dir) = dir.filter(|dir| dir.is_absolute()) else {
        return Ok(None);
    };
    let content = credential_file::read(&dir.join("settings"))?;
    Ok(content
        .as_deref()
        .and_then(|text| global_api_key(text, base_url)))
}

// Accept only unambiguous, single-line entries written by the Python CLI.
fn global_api_key(content: &str, base_url: &str) -> Option<String> {
    let mut in_default = false;
    let mut host = None;
    let mut key = None;
    for line in content.lines() {
        let line = line.trim_end();
        if line.trim_start().starts_with(['#', ';']) || line.is_empty() {
            continue;
        }
        if line.starts_with('[') {
            in_default = line == "[default]";
        } else if in_default {
            if line.starts_with(char::is_whitespace) {
                return None;
            }
            let (name, value) = line.split_once(['=', ':'])?;
            let slot = match name.trim_end().to_ascii_lowercase().as_str() {
                "base_url" => &mut host,
                "api_key" => &mut key,
                _ => continue,
            };
            if slot.replace(value.trim_start()).is_some() {
                return None;
            }
        }
    }
    if normalize_base_url(host.unwrap_or(DEFAULT_BASE_URL)).ok()? == base_url {
        key.filter(|key| !key.is_empty() && !key.contains(char::is_whitespace))
            .map(str::to_owned)
    } else {
        None
    }
}

fn netrc_for_url(content: &str, base_url: &str) -> Option<String> {
    // Match the full authority including the port. A different service on
    // the same host must not inherit its credentials.
    let uri: Uri = base_url.parse().ok()?;
    let machine = uri.authority()?.as_str();
    parse_netrc(content, machine).or_else(|| match machine {
        "api.forge.coreweave.com" => parse_netrc(content, "api.wandb.ai"),
        "api.qa.forge.coreweave.com" => parse_netrc(content, "api.qa.wandb.ai"),
        _ => None,
    })
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn unsupported_modes_never_start_online_runs() {
        assert_eq!("offline".parse::<Mode>().unwrap(), Mode::Offline);
        assert_eq!("dryrun".parse::<Mode>().unwrap(), Mode::Offline);
        assert_eq!("online".parse::<Mode>().unwrap(), Mode::Online);
        for value in ["disabled", "shared", "offine", ""] {
            assert!(value.parse::<Mode>().is_err(), "input {value:?}");
        }
    }

    #[test]
    fn base_url_requires_a_valid_endpoint() {
        for url in [
            "http://api.wandb.ai",
            "http://API.FORGE.COREWEAVE.COM:80",
            "https://forge.coreweave.com",
            "example.com",
            "ftp://example.com",
            "https://user:secret@example.com",
            "https://example.com?key=secret",
            "https://example.com/#secret",
            "http://example.com:65536",
            "http://example.com:invalid",
        ] {
            let error = normalize_base_url(url).expect_err(url);
            assert!(!error.to_string().contains("secret"));
        }
        assert_eq!(
            normalize_base_url("https://forge.coreweave.com/api/wandb/").unwrap(),
            DEFAULT_BASE_URL
        );
        assert_eq!(
            normalize_base_url("http://[::1]:8080/prefix/").unwrap(),
            "http://[::1]:8080/prefix"
        );
    }

    #[test]
    fn api_and_ui_hosts_match_the_python_sdk() {
        for (api, ui) in [
            ("https://api.wandb.ai", "https://forge.coreweave.com/wandb"),
            (
                "https://api.qa.forge.coreweave.com",
                "https://qa.forge.coreweave.com/wandb",
            ),
            (
                "https://api.wandb.test:8000/a",
                "https://app.wandb.test:8000/a",
            ),
            ("https://api.wandb.example/a", "https://wandb.example/a"),
            (
                "https://api.example.com:8443/prefix",
                "https://app.example.com:8443/prefix",
            ),
            (
                "http://127.0.0.1:1234/api.foo",
                "http://127.0.0.1:1234/api.foo",
            ),
        ] {
            assert_eq!(app_url(api), ui);
        }
    }

    #[test]
    fn credentials_require_https_or_a_loopback_ip() {
        for url in [
            "http://localhost",
            "http://example.com",
            "http://127.0.0.1.evil",
        ] {
            assert!(validate_token_url(url).is_err());
        }
        for url in [
            "http://127.0.0.1:8080",
            "http://[::1]",
            "https://example.com",
        ] {
            assert!(validate_token_url(url).is_ok());
        }
    }

    #[test]
    fn legacy_settings_key_requires_matching_server() {
        let text = "[default]\nbase_url = https://example.com/api/\napi_key = key\n";
        assert_eq!(
            global_api_key(text, "https://example.com/api").as_deref(),
            Some("key")
        );
        assert_eq!(global_api_key(text, "https://example.com"), None);
        assert_eq!(global_api_key(text, DEFAULT_BASE_URL), None);
        assert_eq!(
            global_api_key(
                &format!("{text}base_url = {DEFAULT_BASE_URL}"),
                DEFAULT_BASE_URL
            ),
            None
        );
    }

    #[test]
    fn browser_login_requires_an_exact_url_and_a_refresh_token() -> Result<()> {
        let dir = tempfile::tempdir()?;
        let cache = dir.path().join("credentials.json");
        assert!(!has_browser_login(&cache, DEFAULT_BASE_URL)?);
        fs::write(
            &cache,
            r#"{"credentials":{"https://other":{"access_token":"jwt"}},"user_credentials":{"https://host":{"refresh_token":"secret"}}}"#,
        )?;
        assert!(has_browser_login(&cache, "https://host")?);
        assert!(!has_browser_login(&cache, "https://host:1234")?);
        assert!(!has_browser_login(&cache, "https://other")?);
        fs::write(
            &cache,
            r#"{"user_credentials":{"https://host":{"access_token":"secret"}}}"#,
        )?;
        let error = has_browser_login(&cache, "https://host").unwrap_err();
        assert!(!error.to_string().contains("secret"));
        Ok(())
    }

    #[test]
    fn netrc_scopes_keys_to_the_full_authority() {
        let netrc = "machine api.wandb.ai password old\n\
                     machine local:8080 login default password service\n";
        assert_eq!(
            netrc_for_url(netrc, DEFAULT_BASE_URL).as_deref(),
            Some("old")
        );
        assert_eq!(
            netrc_for_url(netrc, "http://local:8080/api").as_deref(),
            Some("service")
        );
        assert_eq!(netrc_for_url(netrc, "http://local:9000"), None);
        assert_eq!(
            netrc_for_url(netrc, "https://api.forge.coreweave.com.evil"),
            None
        );
        assert_eq!(
            netrc_for_url(netrc, "https://api.forge.coreweave.com:8443"),
            None
        );
        let updated = format!("{netrc}machine api.forge.coreweave.com password new");
        assert_eq!(
            netrc_for_url(&updated, DEFAULT_BASE_URL).as_deref(),
            Some("new")
        );
    }

    #[test]
    fn run_settings_paths() {
        let settings = RunSettings {
            credentials: None,
            base_url: DEFAULT_BASE_URL.to_string(),
            entity: "team".to_string(),
            mode: Mode::Offline,
            project: "proj".to_string(),
            run_id: "abcd1234".to_string(),
            run_name: String::new(),
            run_tags: vec![],
            start_time: UNIX_EPOCH,
            sampling_interval: None,
            timespec: "20260101_120000".to_string(),
            wandb_dir: PathBuf::from("/tmp/wandb"),
        };
        assert_eq!(
            settings.sync_dir(),
            Path::new("/tmp/wandb/offline-run-20260101_120000-abcd1234")
        );
        assert_eq!(
            settings.sync_file(),
            settings.sync_dir().join("run-abcd1234.wandb")
        );
        assert_eq!(
            settings.run_url(),
            "https://forge.coreweave.com/wandb/team/proj/runs/abcd1234"
        );
    }

    #[test]
    fn project_and_run_id_are_url_segments() -> Result<()> {
        let settings = Settings {
            base_url: Some(DEFAULT_BASE_URL.into()),
            entity: Some("a-team".into()),
            mode: Some(Mode::Offline),
            run_id: Some("seed=1+2%2F".into()),
            ..Settings::for_project("café test")
        };
        assert_eq!(
            RunSettings::resolve(&settings)?.run_url(),
            "https://forge.coreweave.com/wandb/a-team/caf%C3%A9%20test/runs/seed=1+2%252F"
        );
        for invalid in ["", "a/b", "demo?", &"p".repeat(129)] {
            assert!(Settings::for_project(invalid).project().is_err());
        }
        Ok(())
    }

    #[test]
    fn unsafe_ids_are_rejected_before_constructing_paths() {
        for id in [
            "",
            ".",
            "..",
            " a",
            "a ",
            "foo/../../abc",
            "a\\b",
            "a:b",
            "a\0b",
            "a#b",
        ] {
            let settings = Settings {
                mode: Some(Mode::Offline),
                base_url: Some(DEFAULT_BASE_URL.into()),
                run_id: Some(id.into()),
                ..Settings::default()
            };
            assert!(RunSettings::resolve(&settings).is_err(), "ID {id:?}");
        }
    }

    #[test]
    fn conflicting_credentials_are_rejected_and_debug_omits_the_key() -> Result<()> {
        let dir = tempfile::tempdir()?;
        let token = dir.path().join("token.jwt");
        let cache = dir.path().join(".config/wandb/credentials.json");
        fs::write(&token, "test-token\n")?;
        let mut settings = Settings {
            mode: Some(Mode::Online),
            base_url: Some(DEFAULT_BASE_URL.into()),
            api_key: Some("private-key".into()),
            identity_token_file: Some(token.clone()),
            credentials_file: Some(cache.clone()),
            root_dir: Some(dir.path().into()),
            run_id: Some("one".into()),
            ..Settings::default()
        };
        assert!(!format!("{settings:?}").contains("private-key"));
        assert!(settings.has_credentials().is_err());
        assert!(RunSettings::resolve(&settings).is_err());
        settings.api_key = None;
        assert_eq!(settings.api_key()?, None);
        let run = RunSettings::resolve(&settings)?;
        let proto = run.to_proto()?;
        assert_eq!(proto.api_key, None);
        assert_eq!(proto.identity_token_file.as_deref(), token.to_str());
        assert_eq!(proto.credentials_file.as_deref(), cache.to_str());
        run.create_dirs()?;
        assert!(cache.parent().unwrap().is_dir());
        assert!(!cache.exists());
        assert_eq!(fs::read_to_string(&token)?, "test-token\n");
        Ok(())
    }

    #[test]
    fn invalid_identity_token_files_never_fall_back_to_api_keys() -> Result<()> {
        let dir = tempfile::tempdir()?;
        let empty = dir.path().join("empty");
        fs::write(&empty, "")?;
        for token in [empty, dir.path().to_owned(), dir.path().join("missing")] {
            let settings = Settings {
                mode: Some(Mode::Online),
                base_url: Some(DEFAULT_BASE_URL.into()),
                identity_token_file: Some(token),
                credentials_file: Some(dir.path().join("cache.json")),
                run_id: Some("one".into()),
                ..Settings::default()
            };
            assert!(
                matches!(RunSettings::resolve(&settings), Err(Error::InvalidInput(message)) if message.contains("identity token"))
            );
        }
        Ok(())
    }

    #[test]
    fn monitor_tracks_the_client_without_collecting_machine_metadata() -> Result<()> {
        let settings = Settings {
            base_url: Some(DEFAULT_BASE_URL.into()),
            run_id: Some("monitor".into()),
            ..Settings::default()
                .with_mode(Mode::Offline)
                .with_system_metrics(true)
                .with_system_metrics_interval(Duration::from_millis(250))
        };
        let proto = RunSettings::resolve(&settings)?.to_proto()?;
        assert_eq!(proto.x_disable_stats, Some(false));
        assert_eq!(proto.x_disable_machine_info, Some(false));
        assert_eq!(proto.x_disable_meta, Some(true));
        assert_eq!(proto.x_stats_pid, i32::try_from(std::process::id()).ok());
        assert_eq!(proto.x_stats_sampling_interval, Some(0.25));
        assert_eq!(proto.x_stats_typed, Some(true));
        for interval in [Duration::from_millis(99), Duration::MAX] {
            let invalid = settings.clone().with_system_metrics_interval(interval);
            assert!(matches!(
                RunSettings::resolve(&invalid),
                Err(Error::InvalidInput(_))
            ));
        }
        Ok(())
    }

    #[test]
    fn offline_runs_omit_credentials_and_never_reuse_a_log() -> Result<()> {
        let dir = tempfile::tempdir()?;
        let cache = dir.path().join("cache/credentials.json");
        let run = RunSettings::resolve(&Settings {
            mode: Some(Mode::Offline),
            base_url: Some(DEFAULT_BASE_URL.into()),
            api_key: Some("private-key".into()),
            identity_token_file: Some("token.jwt".into()),
            credentials_file: Some(cache.clone()),
            run_id: Some("two".into()),
            system_metrics: Some(false),
            root_dir: Some(dir.path().into()),
            ..Settings::default()
        })?;
        let proto = run.to_proto()?;
        assert_eq!(proto.api_key, None);
        assert_eq!(proto.identity_token_file, None);
        assert_eq!(proto.credentials_file, None);
        assert_eq!(proto.x_primary, Some(true));
        assert_eq!(proto.x_disable_stats, Some(true));
        assert_eq!(proto.x_disable_machine_info, Some(true));
        assert_eq!(proto.x_disable_meta, Some(true));
        assert_eq!(proto.x_stats_pid, None);
        assert!(proto.x_start_time.is_some_and(|t| t > 0.0));
        assert_eq!(proto.x_history_value_encoding_json, Some(true));
        run.create_dirs()?;
        assert!(!cache.parent().unwrap().exists());
        assert_eq!(
            run.create_dirs().unwrap_err().kind(),
            std::io::ErrorKind::AlreadyExists
        );
        Ok(())
    }
}
