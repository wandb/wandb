//! Session and run settings, including credential resolution.

use std::path::PathBuf;
use std::time::{SystemTime, UNIX_EPOCH};
use std::{env, fmt, fs};

use http::Uri;
use percent_encoding::{AsciiSet, NON_ALPHANUMERIC, utf8_percent_encode};

use crate::run::{FINISH_TIMEOUT, INIT_TIMEOUT};
use crate::{Error, Result, wandb_internal as pb};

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
/// let settings = wandb::Settings {
///     project: Some("my-project".to_string()),
///     ..Default::default()
/// };
/// ```
#[derive(Clone, Default)]
pub struct Settings {
    /// W&B API key.
    ///
    /// Falls back to `WANDB_API_KEY`, then to the entry for the W&B server
    /// host in the netrc file (`NETRC` or `~/.netrc`), where `wandb login`
    /// stores keys.
    pub api_key: Option<String>,

    /// URL of the W&B server. Falls back to `WANDB_BASE_URL`, then to
    /// `https://api.forge.coreweave.com`.
    pub base_url: Option<String>,

    /// Initial run configuration as a JSON object. Use [`crate::Run::update_config`]
    /// to add or update keys after the run starts.
    pub config: Option<crate::Value>,

    /// File that caches access tokens obtained via the identity token.
    /// Falls back to `WANDB_CREDENTIALS_FILE`, then to
    /// `~/.config/wandb/credentials.json`.
    pub credentials_file: Option<PathBuf>,

    /// Entity (user or team) that owns the run. Falls back to
    /// `WANDB_ENTITY`, then to the server-side default entity.
    pub entity: Option<String>,

    /// File containing a JWT identity token for authentication via identity
    /// federation. Falls back to `WANDB_IDENTITY_TOKEN_FILE`. Takes
    /// precedence over the API key when set.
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
    /// Returns an error for an invalid URL, unreadable netrc file or invalid UTF-8.
    pub fn api_key(&self) -> Result<Option<String>> {
        if self.identity_token_file().is_some() {
            return Ok(None);
        }
        self.api_key_for(&self.base_url()?)
    }

    pub(crate) fn api_key_for(&self, base_url: &str) -> Result<Option<String>> {
        let key = if let Some(key) = &self.api_key {
            Some(key.clone())
        } else if let Some(key) = env_text("WANDB_API_KEY")?.filter(|s| !s.is_empty()) {
            Some(key)
        } else {
            netrc_api_key(base_url)?
        };
        Ok(key.filter(|key| !key.trim().is_empty()))
    }

    /// The resolved identity token file, if any.
    #[must_use]
    pub fn identity_token_file(&self) -> Option<PathBuf> {
        self.identity_token_file
            .clone()
            .or_else(|| env_path("WANDB_IDENTITY_TOKEN_FILE"))
    }

    /// The cache file for access tokens obtained through identity federation.
    ///
    /// # Errors
    /// Returns an error if the path is invalid or no home directory or
    /// explicit cache path is available.
    pub fn credentials_file(&self) -> Result<PathBuf> {
        let path = self
            .credentials_file
            .clone()
            .or_else(|| env_path("WANDB_CREDENTIALS_FILE"))
            .or_else(|| home_dir().map(|home| home.join(".config/wandb/credentials.json")))
            .ok_or_else(|| {
                Error::InvalidInput(
                    "no home directory, set WANDB_CREDENTIALS_FILE to cache access tokens".into(),
                )
            })?;
        if path.file_name().is_none() || path.is_dir() {
            return Err(Error::InvalidInput(
                "expected a credentials file path".into(),
            ));
        }
        Ok(path)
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
}

impl Credentials {
    fn resolve(settings: &Settings, base_url: &str) -> Result<Self> {
        if let Some(token) = settings.identity_token_file() {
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
            return Ok(Self::IdentityToken { token, cache });
        }
        settings
            .api_key_for(base_url)?
            .map(Self::ApiKey)
            .ok_or_else(|| {
                Error::InvalidInput(
                    "online runs require WANDB_API_KEY or WANDB_IDENTITY_TOKEN_FILE".into(),
                )
            })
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

    fn app_url(&self) -> &str {
        match self.base_url.as_str() {
            DEFAULT_BASE_URL | "https://api.wandb.ai" => "https://forge.coreweave.com/wandb",
            "https://api.qa.forge.coreweave.com" | "https://api.qa.wandb.ai" => {
                "https://qa.forge.coreweave.com/wandb"
            }
            other => other,
        }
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
            self.app_url(),
            utf8_percent_encode(&self.entity, SEGMENT),
            utf8_percent_encode(&self.project, SEGMENT),
            utf8_percent_encode(&self.run_id, ID)
        )
    }

    /// Creates the local directories that wandb-core writes run data to.
    pub fn create_dirs(&self) -> std::io::Result<()> {
        if let Some(Credentials::IdentityToken { cache, .. }) = &self.credentials
            && let Some(parent) = cache.parent()
        {
            let mut dir = fs::DirBuilder::new();
            #[cfg(unix)]
            {
                use std::os::unix::fs::DirBuilderExt;
                dir.mode(0o700);
            }
            dir.recursive(true).create(parent)?;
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
            app_url: Some(self.app_url().to_owned()),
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
            // Own the run's files without starting the system monitor.
            x_primary: Some(true),
            x_disable_stats: Some(true),
            x_disable_machine_info: Some(true),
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
        match &self.credentials {
            Some(Credentials::ApiKey(key)) => proto.api_key = Some(key.clone()),
            Some(Credentials::IdentityToken { token, cache }) => {
                proto.identity_token_file = path(token.clone())?;
                proto.credentials_file = path(cache.clone())?;
            }
            None => {}
        }
        Ok(proto)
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

fn env_path(name: &str) -> Option<PathBuf> {
    env::var_os(name)
        .filter(|v| !v.is_empty())
        .map(PathBuf::from)
}

fn home_dir() -> Option<PathBuf> {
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

/// Looks up the API key for the given base URL's host in the netrc file,
/// where `wandb login` stores API keys.
fn netrc_api_key(base_url: &str) -> Result<Option<String>> {
    let Some(path) = env_path("NETRC").or_else(find_default_netrc) else {
        return Ok(None);
    };
    match fs::read_to_string(path) {
        Ok(content) => Ok(netrc_for_url(&content, base_url)),
        Err(error) if error.kind() == std::io::ErrorKind::NotFound => Ok(None),
        Err(error) => Err(error.into()),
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

fn find_default_netrc() -> Option<PathBuf> {
    let home = home_dir()?;
    [".netrc", "_netrc"]
        .iter()
        .map(|name| home.join(name))
        .find(|p| p.exists())
}

/// Returns the password for the given machine in netrc-formatted `content`.
///
/// Supports entries written by `wandb login`, comments and macro bodies.
/// Fail closed on unknown directives to avoid using another machine's key.
fn parse_netrc(content: &str, machine: &str) -> Option<String> {
    // Flatten to a token stream with comments and macro bodies removed.
    let mut tokens = Vec::new();
    let mut in_macdef = false;
    for line in content.lines() {
        if in_macdef {
            in_macdef = !line.trim().is_empty();
            continue;
        }
        for token in line.split_whitespace() {
            if token.starts_with('#') {
                break;
            }
            tokens.push(token);
            if token == "macdef" {
                in_macdef = true;
                break;
            }
        }
    }

    let mut password = None;
    let mut fallback = None;
    let mut destination: Option<&mut Option<&str>> = None;
    let mut tokens = tokens.into_iter();
    while let Some(token) = tokens.next() {
        match token {
            "machine" => {
                let name = tokens.next()?.trim_matches(['\'', '"']);
                destination = (name == machine).then_some(&mut password);
            }
            "login" | "user" | "account" => {
                // For example, "login default" must not change credential scope.
                tokens.next()?;
            }
            "default" => destination = Some(&mut fallback),
            "macdef" => destination = None,
            "password" => {
                let value = tokens.next()?.trim_matches(['\'', '"']);
                if let Some(slot) = destination.as_deref_mut() {
                    *slot = Some(value);
                }
            }
            _ => return None,
        }
    }
    password.or(fallback).map(str::to_owned)
}

#[cfg(test)]
mod tests {
    use std::path::Path;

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
    fn parse_netrc_finds_machine() {
        let netrc = "\
machine example.com\n  login user\n  password secret1\n\
machine api.wandb.ai\n  login user\n  password secret2\n";
        assert_eq!(
            parse_netrc(netrc, "api.wandb.ai").as_deref(),
            Some("secret2")
        );
        assert_eq!(
            parse_netrc(netrc, "example.com").as_deref(),
            Some("secret1")
        );
        assert_eq!(parse_netrc(netrc, "other.com"), None);
    }

    #[test]
    fn parse_netrc_default_entry() {
        let netrc = "machine example.com password a\ndefault password b\n";
        assert_eq!(parse_netrc(netrc, "missing.com").as_deref(), Some("b"));
    }

    #[test]
    fn parse_netrc_machine_beats_default() {
        let netrc = "default password fallback\nmachine api.wandb.ai password real\n";
        assert_eq!(parse_netrc(netrc, "api.wandb.ai").as_deref(), Some("real"));
    }

    #[test]
    fn parse_netrc_ignores_comments() {
        let netrc = "\
machine api.wandb.ai\n  login user\n  # password hint: in the vault\n  password real\n";
        assert_eq!(parse_netrc(netrc, "api.wandb.ai").as_deref(), Some("real"));
    }

    #[test]
    fn parse_netrc_missing_password_cannot_consume_other_entries() {
        let netrc = "machine bad password # absent\nmachine good password secret";
        assert_eq!(parse_netrc(netrc, "bad"), None);
    }

    #[test]
    fn parse_netrc_skips_macdef_bodies() {
        let netrc = "\
macdef init\nmachine evil.com password stolen\n\n\
machine api.wandb.ai password real\n";
        assert_eq!(parse_netrc(netrc, "api.wandb.ai").as_deref(), Some("real"));
        assert_eq!(parse_netrc(netrc, "evil.com"), None);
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
    fn identity_token_takes_precedence_and_debug_omits_the_key() -> Result<()> {
        let dir = tempfile::tempdir()?;
        let token = dir.path().join("token.jwt");
        let cache = dir.path().join(".config/wandb/credentials.json");
        fs::write(&token, "test-token\n")?;
        let settings = Settings {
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
                api_key: Some("private-key".into()),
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
