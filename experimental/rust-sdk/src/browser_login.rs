//! OAuth authorization code flow with PKCE, compatible with the Python SDK.

use std::io::{self, Read, Write};
use std::net::{Ipv4Addr, TcpListener, TcpStream};
use std::path::Path;
use std::time::{Duration, Instant};

use base64::{Engine, engine::general_purpose::URL_SAFE_NO_PAD};
use chrono::{Datelike, TimeDelta, Utc};
use rand::{TryRngCore, rngs::OsRng};
use serde_json::{Map, Value, json};
use sha2::{Digest, Sha256};
use subtle::ConstantTimeEq;

use crate::credential_file;
use crate::settings::{app_url, validate_token_url};
use crate::{Error, Mode, Result, Settings};

// Match wandb-core's CLIClientID and the Python client's browser timeouts.
const CLIENT_ID: &str = "wandb-cli";
const LOGIN_TIMEOUT: Duration = Duration::from_secs(300);
const REQUEST_TIMEOUT: Duration = Duration::from_secs(5);
const EXCHANGE_TIMEOUT: Duration = Duration::from_secs(30);
const VERIFIER_BYTES: usize = 64;

/// Sign in using a local browser and store the login for subsequent runs.
///
/// `open` should open or display the consent URL and return immediately.
/// Use a browser on this machine, since the redirect goes to a loopback
/// port. The SDK waits up to five minutes for consent. Only wandb-core
/// refreshes the stored tokens.
///
/// # Errors
/// Fails in offline mode, when an API key or identity token takes precedence,
/// or if the browser flow, token exchange or credential storage fails.
pub fn login_with_browser(
    settings: &Settings,
    open: impl FnOnce(&str) -> Result<()>,
) -> Result<()> {
    if settings.mode()? == Mode::Offline {
        return Err(Error::InvalidInput("cannot log in while offline".into()));
    }
    let base = settings.base_url()?;
    validate_token_url(&base)?;
    if settings.api_key()?.is_some() || settings.identity_token_file().is_some() {
        return Err(Error::InvalidInput(
            "a configured API key or identity token would override browser login".into(),
        ));
    }
    let cache = settings.credentials_file()?;
    login(&base, &cache, open, LOGIN_TIMEOUT)
}

fn app_origin(base: &str) -> Result<String> {
    // The consent and redirect pages are at the app origin, outside /wandb.
    let invalid = || Error::InvalidInput("invalid W&B app URL".into());
    let app: http::Uri = app_url(base).parse().map_err(|_| invalid())?;
    let (scheme, authority) = app.scheme_str().zip(app.authority()).ok_or_else(invalid)?;
    Ok(format!("{scheme}://{authority}"))
}

fn login(
    base: &str,
    cache: &Path,
    open: impl FnOnce(&str) -> Result<()>,
    timeout: Duration,
) -> Result<()> {
    let origin = app_origin(base)?;
    let listener = TcpListener::bind((Ipv4Addr::LOCALHOST, 0))?;
    listener.set_nonblocking(true)?;
    let host = listener.local_addr()?.to_string();
    let redirect = format!("http://{host}/callback");
    // Use independent random bytes for the verifier and the callback state.
    let mut random = [0; VERIFIER_BYTES + 24];
    OsRng
        .try_fill_bytes(&mut random)
        .map_err(|_| io::Error::other("cannot generate browser login secrets"))?;
    let verifier = URL_SAFE_NO_PAD.encode(&random[..VERIFIER_BYTES]);
    let challenge = URL_SAFE_NO_PAD.encode(Sha256::digest(verifier.as_bytes()));
    let state = URL_SAFE_NO_PAD.encode(&random[VERIFIER_BYTES..]);
    let query = form_urlencoded::Serializer::new(String::new())
        .extend_pairs([
            ("client_id", CLIENT_ID),
            ("response_type", "code"),
            ("redirect_uri", &redirect),
            ("state", &state),
            ("code_challenge", &challenge),
            ("code_challenge_method", "S256"),
        ])
        .finish();
    open(&format!("{origin}/cli-login?{query}"))?;

    let deadline = Instant::now() + timeout;
    while Instant::now() < deadline {
        let mut stream = match listener.accept() {
            Ok((stream, _)) => stream,
            Err(e) if e.kind() == io::ErrorKind::WouldBlock => {
                std::thread::sleep(Duration::from_millis(20));
                continue;
            }
            Err(e) => return Err(e.into()),
        };
        stream.set_nonblocking(false)?;
        stream.set_write_timeout(Some(REQUEST_TIMEOUT))?;
        let Some(code) = callback(&mut stream, &host, &state, deadline) else {
            // Ignore unrelated local requests, including browser preconnects.
            let _ = stream.write_all(
                b"HTTP/1.1 400 Bad Request\r\nCache-Control: no-store\r\nConnection: close\r\n\r\n",
            );
            continue;
        };
        let timeout = deadline
            .saturating_duration_since(Instant::now())
            .clamp(Duration::from_secs(1), EXCHANGE_TIMEOUT);
        let result = code
            .and_then(|code| exchange(base, &code, &redirect, &verifier, timeout))
            .and_then(|tokens| save(cache, base, tokens));
        // The browser must not see success until the login has been saved.
        let page = if result.is_ok() {
            "success"
        } else {
            "cancelled"
        };
        let _ = write!(
            stream,
            "HTTP/1.1 302 Found\r\nLocation: {origin}/cli-login-{page}\r\nCache-Control: no-store\r\nReferrer-Policy: no-referrer\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"
        );
        return result;
    }
    Err(io::Error::new(io::ErrorKind::TimedOut, "browser login timed out").into())
}

/// Only a callback with matching state can complete or cancel this login.
fn callback(
    stream: &mut TcpStream,
    host: &str,
    state: &str,
    deadline: Instant,
) -> Option<Result<String>> {
    let deadline = deadline.min(Instant::now() + REQUEST_TIMEOUT);
    let mut bytes = [0; 16 * 1024];
    let mut n = 0;
    loop {
        stream
            .set_read_timeout(Some(deadline.checked_duration_since(Instant::now())?))
            .ok()?;
        let count = stream.read(&mut bytes[n..]).ok()?;
        if count == 0 || Instant::now() >= deadline {
            return None;
        }
        n += count;
        let mut headers = [httparse::EMPTY_HEADER; 48];
        let mut request = httparse::Request::new(&mut headers);
        if request.parse(&bytes[..n]).ok()?.is_partial() {
            continue;
        }
        if request.method != Some("GET")
            || !request
                .headers
                .iter()
                .any(|h| h.name.eq_ignore_ascii_case("host") && h.value == host.as_bytes())
        {
            return None;
        }
        return authorization_code(request.path?, state);
    }
}

fn authorization_code(path: &str, state: &str) -> Option<Result<String>> {
    let query = path.strip_prefix("/callback?")?;
    let mut matched = false;
    let mut code = None;
    let mut denied = false;
    for (key, value) in form_urlencoded::parse(query.as_bytes()) {
        match key.as_ref() {
            "state" if !matched && bool::from(state.as_bytes().ct_eq(value.as_bytes())) => {
                matched = true;
            }
            "code" if code.is_none() => code = Some(value.into_owned()),
            "state" | "code" => return None,
            "error" => denied = true,
            _ => {}
        }
    }
    if !matched {
        return None;
    }
    Some(
        code.filter(|code| !denied && !code.is_empty())
            .ok_or_else(|| Error::Server("browser login was not approved".into())),
    )
}

fn exchange(
    base: &str,
    code: &str,
    redirect: &str,
    verifier: &str,
    timeout: Duration,
) -> Result<Value> {
    // Never forward a code or verifier to a redirect target or a loopback proxy.
    let agent = ureq::Agent::config_builder()
        .proxy(None)
        .max_redirects(0)
        .http_status_as_error(false)
        .timeout_global(Some(timeout))
        .build()
        .new_agent();
    let mut response = agent
        .post(format!("{base}/oidc/token"))
        .send_form([
            ("grant_type", "authorization_code"),
            ("client_id", CLIENT_ID),
            ("code", code),
            ("redirect_uri", redirect),
            ("code_verifier", verifier),
        ])
        .map_err(|_| Error::Server("failed to exchange the authorization code".into()))?;
    if !response.status().is_success() {
        return Err(Error::Server(format!(
            "token exchange failed with HTTP {}",
            response.status().as_u16()
        )));
    }
    let bytes = response
        .body_mut()
        .with_config()
        .limit(64 * 1024)
        .read_to_vec()
        .map_err(|_| Error::UnexpectedResponse("could not read token response"))?;
    parse_tokens(&bytes)
}

fn parse_tokens(bytes: &[u8]) -> Result<Value> {
    let body: Value = serde_json::from_slice(bytes)
        .map_err(|_| Error::UnexpectedResponse("invalid token response"))?;
    let token = |name: &str| {
        body[name]
            .as_str()
            .filter(|s| !s.trim().is_empty())
            .ok_or(Error::UnexpectedResponse("incomplete token response"))
    };
    // With an unknown lifetime, mark the token expired so core refreshes it.
    let now = Utc::now();
    let lifetime = &body["expires_in"];
    let expiry = lifetime
        .as_i64()
        .or_else(|| lifetime.as_str()?.parse().ok())
        .and_then(TimeDelta::try_seconds)
        .and_then(|duration| now.checked_add_signed(duration))
        .filter(|t| (1..=9999).contains(&t.year()))
        .unwrap_or(now);
    Ok(json!({
        "access_token": token("access_token")?,
        "refresh_token": token("refresh_token")?,
        "expires_at": expiry.format("%Y-%m-%d %H:%M:%S").to_string(),
    }))
}

/// Serialize updates with wandb-core's refresh using its sibling lock file.
fn save(path: &Path, base: &str, tokens: Value) -> Result<()> {
    credential_file::prepare_cache(path)?;
    credential_file::update(path, |original| {
        let invalid =
            || Error::InvalidInput("refusing to overwrite a malformed credentials file".into());
        let mut data: Map<String, Value> =
            serde_json::from_str(original.unwrap_or("{}")).map_err(|_| invalid())?;
        // Older SDKs expect the separate identity-federation map to exist.
        data.entry("credentials")
            .or_insert_with(|| json!({}))
            .as_object()
            .ok_or_else(invalid)?;
        data.entry("user_credentials")
            .or_insert_with(|| json!({}))
            .as_object_mut()
            .ok_or_else(invalid)?
            .insert(base.to_owned(), tokens);
        Ok(serde_json::to_string_pretty(&data).map_err(io::Error::from)?)
    })
}

#[cfg(test)]
mod tests;
