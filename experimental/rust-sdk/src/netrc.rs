//! Store a verified W&B API key without reformatting other netrc entries.

use std::fs;
use std::io::ErrorKind;
use std::ops::Range;
use std::path::{Path, PathBuf};

use crate::settings::{env_path, home_dir};
use crate::{Error, Result};

pub(crate) fn path() -> Result<Option<PathBuf>> {
    let home = home_dir();
    if let Some(path) = env_path("NETRC") {
        return override_path(path, home.as_deref()).map(Some);
    }
    let Some(home) = home else {
        return Ok(None);
    };
    for name in [".netrc", "_netrc"] {
        let path = home.join(name);
        match fs::symlink_metadata(&path) {
            Ok(_) => return Ok(Some(path)),
            Err(e) if e.kind() == ErrorKind::NotFound => {}
            Err(e) => return Err(e.into()),
        }
    }
    Ok(Some(home.join(if cfg!(windows) {
        "_netrc"
    } else {
        ".netrc"
    })))
}

fn override_path(path: PathBuf, home: Option<&Path>) -> Result<PathBuf> {
    if path.is_absolute() {
        return Ok(path);
    }
    if let (Some(home), Ok(rest)) = (home, path.strip_prefix("~")) {
        return Ok(home.join(rest));
    }
    Err(Error::InvalidInput("NETRC must be an absolute path".into()))
}

pub(crate) fn save(base_url: &str, api_key: &str) -> Result<()> {
    let uri: http::Uri = base_url
        .parse()
        .map_err(|_| Error::InvalidInput("invalid W&B server URL".into()))?;
    let machine = uri
        .authority()
        .ok_or_else(|| Error::InvalidInput("missing W&B server address".into()))?;
    let path = path()?.ok_or_else(|| {
        Error::InvalidInput("set NETRC to an absolute path to save the API key".into())
    })?;
    save_to(&path, machine.as_str(), api_key)
}

fn save_to(path: &Path, machine: &str, api_key: &str) -> Result<()> {
    crate::credential_file::update(path, |original| {
        update(original.unwrap_or_default(), machine, api_key)
    })
}

pub(crate) fn parse_netrc(content: &str, machine: &str) -> Option<String> {
    let range = password_range(content, machine).ok()??;
    Some(content[range].trim_matches(['"', '\'']).to_owned())
}

fn tokens(text: &str) -> Vec<Range<usize>> {
    let mut tokens = Vec::new();
    let mut in_macro = false;
    let mut offset = 0;
    for line in text.split_inclusive('\n') {
        let mut pos = offset;
        offset += line.len();
        if in_macro {
            in_macro = !line.trim().is_empty();
            continue;
        }
        for part in line.split_inclusive(char::is_whitespace) {
            let word = part.trim_end();
            if word.starts_with('#') {
                break;
            }
            if !word.is_empty() {
                tokens.push(pos..pos + word.len());
            }
            if word == "macdef" {
                in_macro = true;
                break;
            }
            pos += part.len();
        }
    }
    tokens
}

/// Only an explicit machine entry authorizes sending a key to this server.
/// Return its range so updating a key preserves comments and unrelated entries.
fn password_range(text: &str, machine: &str) -> Result<Option<Range<usize>>> {
    enum Entry {
        Target,
        Other,
    }
    let invalid = || Error::InvalidInput("cannot safely parse this netrc file".into());
    let mut password = None;
    let mut found = false;
    let mut entry = None;
    let mut tokens = tokens(text).into_iter();
    while let Some(field) = tokens.next() {
        let field = &text[field];
        if field == "default" {
            entry = Some(Entry::Other);
            continue;
        }
        if field == "macdef" {
            entry = None;
            continue;
        }
        let range = tokens.next().ok_or_else(invalid)?;
        let raw = &text[range.clone()];
        let value = ['"', '\'']
            .into_iter()
            .find_map(|quote| raw.strip_prefix(quote)?.strip_suffix(quote))
            .unwrap_or(raw);
        if value.is_empty()
            || value.contains(['"', '\'', '\\'])
            || matches!(value, "machine" | "macdef")
        {
            return Err(invalid());
        }
        match (field, &entry) {
            ("machine", _) if value == machine => {
                if found {
                    return Err(invalid());
                }
                found = true;
                entry = Some(Entry::Target);
            }
            ("machine", _) => entry = Some(Entry::Other),
            ("password", Some(Entry::Target)) => {
                if password.replace(range).is_some() {
                    return Err(invalid());
                }
            }
            ("login" | "user" | "account" | "password", Some(_)) => {}
            _ => return Err(invalid()),
        }
    }
    if found && password.is_none() {
        return Err(invalid());
    }
    Ok(password)
}

fn update(text: &str, machine: &str, api_key: &str) -> Result<String> {
    if [machine, api_key].iter().any(|value| {
        value.is_empty()
            || !value
                .bytes()
                .all(|b| b.is_ascii_alphanumeric() || b"-_.:[]".contains(&b))
    }) {
        return Err(Error::InvalidInput("invalid netrc host or key".into()));
    }
    if let Some(range) = password_range(text, machine)? {
        let mut updated = text.to_owned();
        updated.replace_range(range, api_key);
        Ok(updated)
    } else {
        // Put a new exact match before any catch-all default entry.
        Ok(format!(
            "machine {machine}\n  login user\n  password {api_key}\n{text}"
        ))
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn save_replaces_only_the_exact_machine_password() -> Result<()> {
        let dir = tempfile::tempdir()?;
        let path = dir.path().join(".netrc");
        save_to(&path, "example.org", "one")?;

        let text = "# machine example.org password unrelated\r\n\
            machine example.org:8443 login user password other\r\n\
            machine 'example.org' login user account team\r\n  password old # keep\r\n\
            default login user password fallback";
        fs::write(&path, text)?;
        save_to(&path, "example.org", "new")?;
        assert_eq!(fs::read_to_string(path)?, text.replace("old", "new"));
        Ok(())
    }

    #[test]
    fn unsafe_input_leaves_credentials_untouched() -> Result<()> {
        let dir = tempfile::tempdir()?;
        let path = dir.path().join(".netrc");
        assert!(override_path(".netrc".into(), Some(dir.path())).is_err());
        assert_eq!(override_path("~/.netrc".into(), Some(dir.path()))?, path);
        save_to(&path, "example.org", "one")?;
        let text = fs::read_to_string(&path)?;
        assert!(save_to(&path, "example.org", "two\nmachine attacker").is_err());
        assert_eq!(fs::read_to_string(&path)?, text);

        let duplicate = text.repeat(2);
        fs::write(&path, &duplicate)?;
        assert!(save_to(&path, "example.org", "two").is_err());
        assert_eq!(fs::read_to_string(&path)?, duplicate);
        Ok(())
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
    fn never_send_default_credentials_to_other_servers() {
        let netrc = "default password fallback\nmachine api.wandb.ai password real\n";
        assert_eq!(parse_netrc(netrc, "missing.com"), None);
        assert_eq!(parse_netrc(netrc, "api.wandb.ai").as_deref(), Some("real"));
        let saved = update(netrc, "new.example.com", "new-key").unwrap();
        assert!(saved.ends_with(netrc));
        assert_eq!(
            parse_netrc(&saved, "new.example.com").as_deref(),
            Some("new-key")
        );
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
}
