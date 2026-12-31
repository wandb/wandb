//! Credentials shared by browser login, identity federation and API key storage.

use std::fs::{self, File};
use std::io::{ErrorKind, Write};
#[cfg(unix)]
use std::os::unix::fs::{DirBuilderExt, MetadataExt, OpenOptionsExt};
use std::path::Path;

use crate::{Error, Result};

/// Create missing directories privately without changing existing permissions.
pub(crate) fn prepare_cache(path: &Path) -> std::io::Result<()> {
    if let Some(parent) = path.parent() {
        let mut dir = fs::DirBuilder::new();
        #[cfg(unix)]
        dir.mode(0o700);
        dir.recursive(true).create(parent)?;
    }
    Ok(())
}

/// Read a credential file if present. Avoid blocking on pipes or devices.
pub(crate) fn read(path: &Path) -> Result<Option<String>> {
    match fs::metadata(path) {
        Ok(metadata) if metadata.is_file() => Ok(Some(fs::read_to_string(path)?)),
        Ok(_) => Err(Error::InvalidInput(
            "expected a regular credential file".into(),
        )),
        Err(error) if error.kind() == ErrorKind::NotFound => Ok(None),
        Err(error) => Err(error.into()),
    }
}

/// Atomically update a private credential file in a directory owned by the user.
/// The caller creates the directory when appropriate.
pub(crate) fn update(path: &Path, edit: impl FnOnce(Option<&str>) -> Result<String>) -> Result<()> {
    let unsafe_path =
        || Error::InvalidInput("refusing to write to an unsafe credential file".into());
    if !path.is_absolute() {
        return Err(unsafe_path());
    }
    let parent = path.parent().ok_or_else(unsafe_path)?;
    let dir = fs::symlink_metadata(parent)?;
    if !dir.is_dir() {
        return Err(unsafe_path());
    }
    // The temporary file is private (0600 on Unix) and on the same filesystem.
    let mut temp = tempfile::NamedTempFile::new_in(parent)?;
    #[cfg(unix)]
    let uid = {
        let uid = temp.as_file().metadata()?.uid();
        if dir.uid() != uid || dir.mode() & 0o022 != 0 {
            return Err(unsafe_path());
        }
        uid
    };
    let check = |file: &Path| -> Result<()> {
        let meta = match fs::symlink_metadata(file) {
            Ok(meta) => meta,
            Err(e) if e.kind() == ErrorKind::NotFound => return Ok(()),
            Err(e) => return Err(e.into()),
        };
        if !meta.is_file() || meta.permissions().readonly() {
            return Err(unsafe_path());
        }
        #[cfg(unix)]
        {
            // Core also locks this sibling and may create it with mode 0644.
            let forbidden = if file == path { 0o077 } else { 0o022 };
            if meta.uid() != uid || meta.nlink() != 1 || meta.mode() & forbidden != 0 {
                return Err(unsafe_path());
            }
        }
        Ok(())
    };

    // Lock a sibling, since the write replaces the credential file.
    let mut lock_path = path.as_os_str().to_owned();
    lock_path.push(".lock");
    check(Path::new(&lock_path))?;
    let mut options = File::options();
    #[cfg(unix)]
    options.mode(0o600);
    let lock = options
        .read(true)
        .write(true)
        .create(true)
        .truncate(false)
        .open(lock_path)?;
    fs2::FileExt::try_lock_exclusive(&lock)?;
    check(path)?;
    let original = read(path)?;
    let text = edit(original.as_deref())?;
    temp.write_all(text.as_bytes())?;
    temp.as_file().sync_all()?;
    // Other credential writers may not use our advisory lock.
    check(path)?;
    if read(path)? != original {
        return Err(Error::InvalidInput(
            "credentials changed during login".into(),
        ));
    }
    if original.is_some() {
        temp.persist(path)
    } else {
        temp.persist_noclobber(path)
    }
    .map_err(|e| e.error)?;
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn never_overwrite_concurrent_edits() -> Result<()> {
        let dir = tempfile::tempdir()?;
        let path = dir.path().join("credentials");
        update(&path, |_| Ok("first".into()))?;
        #[cfg(unix)]
        {
            use std::os::unix::fs::PermissionsExt;
            assert_eq!(path.metadata()?.mode() & 0o777, 0o600);
            // Simulate a lock file created by wandb-core.
            fs::set_permissions(
                dir.path().join("credentials.lock"),
                fs::Permissions::from_mode(0o644),
            )?;
        }
        let result = update(&path, |original| {
            assert_eq!(original, Some("first"));
            fs::write(&path, "external update")?;
            Ok("second".into())
        });
        assert!(result.is_err());
        assert_eq!(fs::read_to_string(path)?, "external update");
        Ok(())
    }

    #[cfg(unix)]
    #[test]
    fn never_follow_links_or_write_public_files() -> Result<()> {
        use std::os::unix::fs::{PermissionsExt, symlink};
        let dir = tempfile::tempdir()?;
        let path = dir.path().join("target");
        let link = dir.path().join(".netrc");
        update(&path, |_| Ok("one".into()))?;
        let original = fs::read_to_string(&path)?;
        symlink(&path, &link)?;
        assert!(update(&link, |_| Ok("two".into())).is_err());
        assert!(link.is_symlink());
        fs::set_permissions(&path, fs::Permissions::from_mode(0o644))?;
        assert!(update(&path, |_| Ok("two".into())).is_err());
        assert_eq!(fs::read_to_string(path)?, original);
        Ok(())
    }
}
