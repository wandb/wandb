//! Explicit login for applications that want to verify credentials before a run.

use std::io::{self, IsTerminal, Write};
use std::sync::Mutex;
use std::time::{Duration, Instant};

use crossterm::event::{self, Event, KeyCode, KeyEventKind, KeyModifiers};
use crossterm::terminal;

use crate::settings::{app_url, validate_token_url};
use crate::{Error, Mode, Result, Session, Settings, netrc};

/// When to ask for an API key on the controlling terminal.
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub enum LoginPrompt {
    /// Never read from the terminal. This is the default.
    #[default]
    Never,
    /// Ask only when no credentials are configured.
    IfMissing,
    /// Ignore configured credentials and request a new key (relogin).
    Always,
}

/// Options for [`login`]. By default, neither prompt nor save API keys.
#[derive(Clone, Copy, Debug, Default)]
pub struct LoginOptions {
    /// Whether to prompt for a new key.
    pub prompt: LoginPrompt,
    /// Only offer sign-in with an existing account when prompting.
    pub force: bool,
    /// Save an explicitly supplied or pasted API key to netrc after verification.
    /// Never copies credentials from the environment or other files into netrc.
    pub save: bool,
    /// Maximum time to wait for each line of terminal input.
    pub timeout: Option<Duration>,
}

/// Verify credentials and return the user's default entity.
///
/// Pass the same settings to [`crate::init`] after login. A pasted key applies
/// to these settings only, unless [`LoginOptions::save`] is set. An offline
/// selection sets [`Settings::mode`] to [`Mode::Offline`]. No global state is
/// changed. Returns `None` offline or if credentials are absent and prompts
/// are disabled. To verify credentials on an existing service, use
/// [`Session::authenticate`].
///
/// # Errors
/// Fails on invalid settings, unavailable terminal, input timeout, failed
/// verification or failure to save a requested key. Settings remain unchanged
/// on error.
pub fn login(settings: &mut Settings, options: LoginOptions) -> Result<Option<String>> {
    if settings.mode()? == Mode::Offline {
        return Ok(None);
    }
    let base = settings.base_url()?;
    validate_token_url(&base)?;
    let mut candidate = settings.clone();
    candidate.base_url = Some(base.clone());
    let entity = if options.prompt != LoginPrompt::Always && candidate.has_credentials()? {
        if let Some(key) = candidate.api_key()? {
            validate_key(&key)?;
        }
        Session::new()?.authenticate(&candidate)?
    } else {
        if options.prompt == LoginPrompt::Never {
            return Ok(None);
        }
        let Some(entity) = prompt(&mut candidate, &base, options)? else {
            settings.mode = Some(Mode::Offline);
            return Ok(None);
        };
        entity
    };
    if options.save
        && let Some(key) = &candidate.api_key
    {
        netrc::save(&base, key)?;
    }
    *settings = candidate;
    Ok(Some(entity))
}

fn validate_key(key: &str) -> Result<()> {
    // Internal client JWTs have three base64url segments. Self-hosted keys
    // can have a server prefix before the first dash.
    let valid = |s: &str| {
        !s.is_empty()
            && s.bytes()
                .all(|c| c.is_ascii_alphanumeric() || matches!(c, b'_' | b'-'))
    };
    let mut segments = key.split('.');
    if segments.clone().count() == 3 && segments.all(valid) {
        return Ok(());
    }
    let (prefix, secret) = key.split_once('-').unwrap_or(("", key));
    if (prefix.is_empty() || valid(prefix)) && secret.len() >= 40 && valid(secret) {
        return Ok(());
    }
    Err(Error::InvalidInput("invalid W&B API key format".into()))
}

fn prompt(settings: &mut Settings, base: &str, options: LoginOptions) -> Result<Option<String>> {
    // Raw mode and the input queue belong to the process.
    static TERMINAL: Mutex<()> = Mutex::new(());
    let _guard = TERMINAL
        .try_lock()
        .map_err(|_| Error::InvalidInput("another login prompt is active".into()))?;
    if !io::stdin().is_terminal() || !io::stderr().is_terminal() {
        return Err(Error::InvalidInput(
            "login requires a terminal, set WANDB_API_KEY for noninteractive use".into(),
        ));
    }
    let mut out = io::stderr();
    writeln!(out, "Logging in to {base}")?;
    let signup = if options.force {
        false
    } else {
        loop {
            writeln!(
                out,
                "1. Create an account\n2. Use an existing account\n3. Work offline"
            )?;
            match input(&mut out, "Select 1, 2 or 3: ", options.timeout)?.as_str() {
                "1" => break true,
                "2" => break false,
                "3" => return Ok(None),
                _ => writeln!(out, "Invalid selection.")?,
            }
        }
    };
    let signup = if signup { "signup=true&" } else { "" };
    let session = Session::new()?;
    settings.identity_token_file = None;
    // Enter raw mode before showing the link or inviting a retry.
    let mut message = format!("Open {}/authorize?{signup}ref=models", app_url(base));
    let mut retries = 2;
    loop {
        let label = format!("{message}\r\nPaste your API key (hidden): ");
        let key = input(&mut out, &label, options.timeout)?;
        if let Err(error) = validate_key(&key) {
            if retries == 0 {
                return Err(error);
            }
            retries -= 1;
            message = "Invalid API key format. Try again.".into();
            continue;
        }
        settings.api_key = Some(key);
        match session.authenticate(settings) {
            Ok(entity) => return Ok(Some(entity)),
            Err(Error::Server(_)) if retries > 0 => {
                retries -= 1;
                message = "Could not verify this key. Try again.".into();
            }
            Err(error) => return Err(error),
        }
    }
}

// Poll in raw mode so a deadline never leaves a background reader consuming
// keystrokes, or the terminal echoing a pasted key. Restore on every return.
fn input(out: &mut impl Write, label: &str, timeout: Option<Duration>) -> Result<String> {
    struct Restore;
    impl Drop for Restore {
        fn drop(&mut self) {
            let _ = terminal::disable_raw_mode();
        }
    }
    if terminal::is_raw_mode_enabled()? {
        return Err(Error::InvalidInput(
            "login requires a normal terminal".into(),
        ));
    }
    terminal::enable_raw_mode()?;
    let _restore = Restore;
    write!(out, "{label}")?;
    out.flush()?;
    let start = Instant::now();
    let mut line = String::new();
    loop {
        if let Some(timeout) = timeout {
            let remaining = timeout.saturating_sub(start.elapsed());
            if remaining.is_zero() || !event::poll(remaining)? {
                return Err(io::Error::new(io::ErrorKind::TimedOut, "login timed out").into());
            }
        }
        let Event::Key(key) = event::read()? else {
            continue;
        };
        if key.kind == KeyEventKind::Release {
            continue;
        }
        match key.code {
            KeyCode::Enter => {
                write!(out, "\r\n")?;
                return Ok(line);
            }
            KeyCode::Esc => break,
            KeyCode::Char('c' | 'd') if key.modifiers.contains(KeyModifiers::CONTROL) => break,
            KeyCode::Backspace => {
                line.pop();
            }
            KeyCode::Char(c) if c.is_ascii_graphic() && line.len() < 8192 => line.push(c),
            _ => return Err(Error::InvalidInput("invalid terminal input".into())),
        }
    }
    Err(io::Error::new(io::ErrorKind::Interrupted, "login cancelled").into())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn accepts_prefixed_keys_and_client_jwts_but_not_injected_fields() {
        let key = "a".repeat(40);
        validate_key(&format!("instance-{key}")).unwrap();
        validate_key("header.body.signature").unwrap();
        for invalid in ["header..signature", &key[1..], &format!("\nlogin x-{key}")] {
            let error = validate_key(invalid).unwrap_err();
            assert!(!error.to_string().contains(invalid));
        }
    }
}
