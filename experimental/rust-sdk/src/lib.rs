// Keep the crate documentation and crates.io quickstart in sync.
#![doc = include_str!("../README.md")]

#[cfg(feature = "browser-login")]
mod browser_login;
mod connection;
mod credential_file;
mod error;
mod fields;
mod launcher;
mod login;
mod netrc;
mod run;
mod session;
mod settings;

#[allow(dead_code, clippy::all, clippy::pedantic, rustdoc::all)]
#[rustfmt::skip]
mod wandb_internal;

#[cfg(feature = "browser-login")]
pub use browser_login::login_with_browser;
pub use error::{Error, Result};
pub use fields::Fields;
pub use login::{LoginOptions, LoginPrompt, login};
pub use run::Run;
pub use serde_json::{Value, json};
pub use session::Session;
pub use settings::{Mode, Settings};

/// Starts a new run in its own session.
///
/// The wandb-core service shuts down when the returned run is finished or
/// dropped. To host several runs in one service process, use [`Session`].
///
/// # Errors
/// Returns an error for invalid settings, service startup failures or
/// a failed run initialization.
pub fn init(settings: Settings) -> Result<Run> {
    Session::new()?.init_run(settings)
}

/// Generates a random ID of `length` lowercase alphanumeric characters.
pub(crate) fn generate_id(length: usize) -> String {
    use rand::Rng;

    const ALPHABET: &[u8] = b"abcdefghijklmnopqrstuvwxyz0123456789";
    let mut rng = rand::rng();
    (0..length)
        .map(|_| ALPHABET[rng.random_range(0..ALPHABET.len())] as char)
        .collect()
}
