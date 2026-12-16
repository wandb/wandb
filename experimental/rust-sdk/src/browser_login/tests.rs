use std::collections::HashMap;
use std::fs;
use std::io::{BufRead, BufReader};

use super::*;

fn private_file(path: &Path, bytes: &[u8]) -> io::Result<()> {
    let mut file = tempfile::NamedTempFile::new_in(path.parent().unwrap())?;
    file.write_all(bytes)?;
    file.persist(path)?;
    Ok(())
}

#[test]
fn consent_pages_are_at_the_app_root() -> Result<()> {
    assert_eq!(
        app_origin("https://api.forge.coreweave.com")?,
        "https://forge.coreweave.com"
    );
    assert_eq!(
        app_origin("https://example.org:8443/prefix")?,
        "https://example.org:8443"
    );
    Ok(())
}

#[test]
fn callbacks_require_matching_state_and_do_not_echo_secrets() {
    for path in [
        "/other?state=ours&code=a",
        "/callback?code=a",
        "/callback?state=other&code=a",
        "/callback?state=ours&state=other&code=a",
        "/callback?state=ours&code=a&code=b",
    ] {
        assert!(authorization_code(path, "ours").is_none(), "path {path}");
    }
    let denied = authorization_code("/callback?state=ours&error=private&code=private", "ours")
        .unwrap()
        .unwrap_err();
    assert!(!denied.to_string().contains("private"));
    assert!(
        authorization_code("/callback?state=ours", "ours")
            .unwrap()
            .is_err()
    );
}

#[test]
fn trickling_request_bytes_do_not_restart_the_callback_timeout() -> Result<()> {
    let listener = TcpListener::bind((Ipv4Addr::LOCALHOST, 0))?;
    let host = listener.local_addr()?.to_string();
    let mut client = TcpStream::connect(&host)?;
    let (mut stream, _) = listener.accept()?;
    let request = format!("/callback?code=c&state=s HTTP/1.1\r\nHost: {host}\r\n\r\n");
    let deadline = Instant::now() + Duration::from_millis(120);
    let writer = std::thread::spawn(move || -> io::Result<()> {
        for byte in b"GET " {
            client.write_all(&[*byte])?;
            std::thread::sleep(Duration::from_millis(50));
        }
        client.write_all(request.as_bytes())
    });
    assert!(callback(&mut stream, &host, "s", deadline).is_none());
    writer.join().unwrap()?;
    Ok(())
}

#[test]
fn insecure_servers_are_rejected_before_consent() {
    let settings = Settings {
        mode: Some(Mode::Online),
        base_url: Some("http://example.invalid".into()),
        ..Settings::default()
    };
    let result = login_with_browser(&settings, |_| panic!("must not request consent"));
    assert!(matches!(result, Err(Error::InvalidInput(_))));
}

#[test]
fn rejects_incomplete_tokens_without_showing_the_response() {
    let error = parse_tokens(br#"{"access_token":"private","refresh_token":123}"#).unwrap_err();
    assert!(!error.to_string().contains("private"));
    let data = parse_tokens(br#"{"access_token":"a","refresh_token":"r","expires_in":"unknown"}"#)
        .unwrap();
    let expiry = chrono::NaiveDateTime::parse_from_str(
        data["expires_at"].as_str().unwrap(),
        "%Y-%m-%d %H:%M:%S",
    )
    .unwrap();
    assert!(expiry <= Utc::now().naive_utc());
}

#[test]
fn malformed_credentials_file_is_preserved() -> Result<()> {
    let dir = tempfile::tempdir()?;
    let cache = dir.path().join("credentials.json");
    private_file(&cache, b"private")?;
    let error = save(&cache, "https://test", json!({})).unwrap_err();
    assert!(error.to_string().contains("malformed"));
    assert!(!error.to_string().contains("private"));
    assert_eq!(fs::read_to_string(&cache)?, "private");
    Ok(())
}

type Form = HashMap<String, String>;

fn token_server(status: &str) -> (String, std::thread::JoinHandle<io::Result<Form>>) {
    let server = TcpListener::bind((Ipv4Addr::LOCALHOST, 0)).unwrap();
    let base = format!("http://{}", server.local_addr().unwrap());
    let body = r#"{"access_token":"a","refresh_token":"r","expires_in":3600}"#;
    let response = format!(
        "HTTP/1.1 {status}\r\nLocation: {base}/untrusted\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{body}",
        body.len()
    );
    let task = std::thread::spawn(move || {
        let (mut stream, _) = server.accept()?;
        stream.set_read_timeout(Some(REQUEST_TIMEOUT))?;
        let mut reader = BufReader::new(&stream);
        let mut line = String::new();
        reader.read_line(&mut line)?;
        assert!(line.starts_with("POST /oidc/token "));
        let mut len = 0;
        loop {
            line.clear();
            if reader.read_line(&mut line)? == 0 || line == "\r\n" {
                break;
            }
            if let Some(value) = line.to_ascii_lowercase().strip_prefix("content-length:") {
                len = value.trim().parse().unwrap();
            }
        }
        let mut body = vec![0; len];
        reader.read_exact(&mut body)?;
        stream.write_all(response.as_bytes())?;
        Ok(form_urlencoded::parse(&body).into_owned().collect())
    });
    (base, task)
}

#[test]
fn code_exchange_rejects_redirects_even_with_a_token_body() -> Result<()> {
    let (base, backend) = token_server("307 Temporary Redirect");
    let error = exchange(&base, "code", "redirect", "verifier", REQUEST_TIMEOUT).unwrap_err();
    assert!(error.to_string().contains("307"));
    backend.join().unwrap()?;
    Ok(())
}

#[test]
fn local_login_proves_pkce_and_only_replaces_the_selected_host() -> Result<()> {
    let (base, backend) = token_server("200 OK");
    let dir = tempfile::tempdir()?;
    let cache = dir.path().join("credentials.json");
    private_file(
        &cache,
        br#"{"credentials":{"jwt":{}},"user_credentials":{"other":{"refresh_token":"keep"}}}"#,
    )?;

    // Simulate the local browser by sending the callback before login starts
    // accepting connections. Inspect its reply after token exchange.
    let mut consent = Form::new();
    let mut browser = None;
    login(
        &base,
        &cache,
        |url| {
            let uri = url.parse::<http::Uri>().unwrap();
            assert_eq!(uri.path(), "/cli-login");
            consent = form_urlencoded::parse(uri.query().unwrap().as_bytes())
                .into_owned()
                .collect();
            let redirect = consent["redirect_uri"].parse::<http::Uri>().unwrap();
            let host = redirect.authority().unwrap();
            let mut stream = TcpStream::connect(host.as_str())?;
            stream.set_read_timeout(Some(REQUEST_TIMEOUT))?;
            write!(
                stream,
                "GET {}?state={}&code=a%2Bb HTTP/1.1\r\nHost: {host}\r\n\r\n",
                redirect.path(),
                consent["state"]
            )?;
            browser = Some(stream);
            Ok(())
        },
        REQUEST_TIMEOUT,
    )?;
    let form = backend.join().unwrap()?;
    assert_eq!(form["redirect_uri"], consent["redirect_uri"]);
    assert_eq!(form["code"], "a+b");
    assert_eq!(consent["code_challenge_method"], "S256");
    assert_eq!(
        consent["code_challenge"],
        URL_SAFE_NO_PAD.encode(Sha256::digest(form["code_verifier"].as_bytes()))
    );
    let mut reply = String::new();
    browser.unwrap().read_to_string(&mut reply)?;
    assert!(reply.contains(&format!("Location: {base}/cli-login-success")));
    assert!(reply.contains("Referrer-Policy: no-referrer"));
    assert!(reply.contains("Cache-Control: no-store"));

    let saved = serde_json::from_slice::<Value>(&fs::read(&cache)?).unwrap();
    assert_eq!(saved["credentials"]["jwt"], json!({}));
    assert_eq!(saved["user_credentials"]["other"]["refresh_token"], "keep");
    assert_eq!(saved["user_credentials"][&base]["refresh_token"], "r");
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        assert_eq!(cache.metadata()?.permissions().mode() & 0o077, 0);
    }
    Ok(())
}
