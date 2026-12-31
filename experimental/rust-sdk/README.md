# W&B Rust SDK (experimental)

Track a training run from Rust with [Weights & Biases](https://wandb.ai). This **experimental, synchronous SDK** implements a small subset of the Python SDK. The public API and the protocol used to talk to `wandb-core` may change between releases.

| Supported | Outside this preview |
| --- | --- |
| Online runs, offline logs and multiple runs per session | Resume, fork, shared and disabled modes |
| Named metrics, one history row per call | Custom steps, partial rows, structured run events, images, tables and other media |
| Initial config, config updates, summary updates and readback | Artifacts, sweeps and queries for past runs |
| API keys, identity federation, saved sessions and opt-in browser login | Notebook prompts and process-wide login state |
| Automatic host, process and available accelerator metrics | Machine metadata snapshots and custom collector configuration |
| Run IDs, names, tags, links and exit codes | Console capture and code snapshots |

## Install

Use Rust 1.88 or newer. On **macOS 13+, Linux with glibc 2.28+ and Windows** (x86-64 or ARM64), Cargo selects the matching `wandb-core` and `wandb-symon` packages. Your application embeds both executables and the protocol bindings. The crates.io packages need no Python, Go, `protoc` or separate service installation. A Git checkout builds the service with Go and the monitor with Rust.

```sh
cargo new wandb-demo
cd wandb-demo
cargo add wandb@=0.32.1-dev.3
```

Each session writes both executables to a private temporary directory, starts the service locally and cleans up on normal shutdown. On Windows, abrupt service termination can leave the monitor running. The application can run offline without downloading anything. On systems that prohibit executing files in the temporary directory, set `TMPDIR` on Unix or `TMP` on Windows to a suitable directory before starting the application.

To use a custom service, set `WANDB_CORE_PATH` to its executable. For system metrics, put a compatible `wandb-symon` (`wandb-symon.exe` on Windows) beside that executable. This overrides the whole bundle. Set `default-features = false` to omit both binaries. Other targets, including musl Linux, require this external setup.

## Log a run offline

Save this as `src/main.rs` and run `cargo run`. Offline mode needs no account.

```no_run
use wandb::{Mode, Settings};

fn main() -> wandb::Result<()> {
    let settings = Settings::for_project("rust-demo")
        .with_mode(Mode::Offline)
        .with_config(("learning_rate", 0.001));
    let run = wandb::init(settings)?;

    run.update_config(("batch_size", 64))?;
    for epoch in 1..=3 {
        let loss = 1.0 / f64::from(epoch);
        wandb::log!(run, epoch, loss)?;
    }
    run.update_summary(("epochs_completed", 3))?;
    println!("Summary: {}", run.summary()?);
    println!("Run directory: {}", run.sync_dir().display());
    run.finish()
}
```

The macro uses variable names as metric keys. Each call writes one history row. Core assigns the step and updates the summary with the latest metric values. The SDK adds a Unix timestamp in seconds unless you supply `_timestamp`.

Runs are stored under `WANDB_DIR/wandb` (default `./wandb`). To upload an offline run later, sign in with the W&B CLI and run `wandb sync <run-directory>` using the printed path.

### Choose how to name metrics

| Use case | One history row |
| --- | --- |
| Mix integers and floats | `wandb::log!(run, epoch, loss)?;` |
| Name an expression or group metrics | `wandb::log!(run, mse = error * error, "val/accuracy" = accuracy)?;` |
| Compute a key at runtime | `run.log((format!("{split}/loss"), loss))?;` |
| Log several values of one type | `run.log([("loss", loss), ("accuracy", accuracy)])?;` |

For a variable number of metrics, collect an iterator of pairs into `wandb::Fields`. The methods `log`, `with_config`, `update_config` and `update_summary` accept pairs, arrays of pairs, `Fields` and existing JSON objects. Use finite numbers. NaN and infinities become JSON null.

## System metrics

Runs collect system metrics by default, including offline. The service starts one `wandb-symon` process for the monitored runs in a session. It samples the Rust process and host, including CPU, memory, disk and network usage. Accelerator metrics depend on the hardware, drivers and permissions. System samples appear separately from training history and do not advance the step.

The default interval is 15 seconds. Short runs may finish before the first sample arrives. To sample more often, set an interval of at least 100 milliseconds.

```no_run
use std::time::Duration;
use wandb::Settings;

let settings = Settings::for_project("rust-demo")
    .with_system_metrics_interval(Duration::from_secs(2));
```

Use `.with_system_metrics(false)` to disable monitoring for one run. For a whole job, set `WANDB_X_DISABLE_STATS=true` or set `WANDB_X_STATS_SAMPLING_INTERVAL` in seconds. Explicit settings take precedence over those two variables. `WANDB_X_DISABLE_MACHINE_INFO=true` disables sampling for every run, even if explicitly enabled. If the monitor cannot start, training metrics still work. Check `logs/debug-internal.log` in the run directory for details.

## Connect to W&B

Remove `.with_mode(Mode::Offline)` from the example and set `WANDB_MODE=online` (the default). `wandb::init` never prompts. It returns an error if online credentials are missing. `run.url()` returns the online link or `None` offline.

Explicit fields in `Settings` override environment variables. You can set `WANDB_PROJECT`, `WANDB_ENTITY`, `WANDB_NAME`, `WANDB_RUN_ID` and comma-separated `WANDB_TAGS`. For a dedicated or self-managed server, set `WANDB_BASE_URL` to its trusted API endpoint. The default is `https://api.forge.coreweave.com`. Authentication requires HTTPS except for local tests on `127.0.0.1` or `[::1]`.

The SDK checks credentials in this order.

1. Set either `Settings::api_key` or `Settings::identity_token_file` for a specific run.
2. For unattended jobs, provide either `WANDB_API_KEY` or `WANDB_IDENTITY_TOKEN_FILE` through your secret manager. Supplying both at the same level is an error.
3. The SDK reads the matching machine entry from `NETRC`, `~/.netrc` or `~/_netrc`. The port must match. For the new cloud endpoint it also checks the legacy `api.wandb.ai` entry. Catch-all passwords are ignored.
4. It checks the global W&B settings file in `WANDB_CONFIG_DIR` (default `~/.config/wandb`) for a key matching the server. A project checkout cannot redirect this lookup.
5. It reuses a saved browser login for the same API URL. Core refreshes expired tokens.

For identity federation, point the identity token file at a readable JWT. Core exchanges it and caches access tokens in `WANDB_CREDENTIALS_FILE` (default `~/.config/wandb/credentials.json`). Keep the source JWT and the cache in separate files. Browser logins use a separate section of that cache. Keep credential files private and use absolute paths.

Use `settings.has_credentials()?` to check locally. To verify credentials before a run, use `session.authenticate(&settings)?` on an existing session or `wandb::login(&mut settings, Default::default())?`. The latter returns `Some(default_entity)` on success or `None` offline or when credentials are absent. Failed verification returns an error.

### Prompt in a terminal

The following example offers account creation, sign-in or offline logging when no credentials are configured. The key is hidden during input. Pass the same settings to `init` to use the selection.

```no_run
use std::time::Duration;
use wandb::{LoginOptions, LoginPrompt, Settings};

fn main() -> wandb::Result<()> {
    let mut settings = Settings::for_project("rust-demo");
    wandb::login(&mut settings, LoginOptions {
        prompt: LoginPrompt::IfMissing,
        timeout: Some(Duration::from_secs(120)),
        ..Default::default()
    })?;
    let run = wandb::init(settings)?;
    run.finish()
}
```

Use `LoginPrompt::Always` to sign in again and `force: true` to offer only an existing account. A timeout or cancellation returns an error. The default `LoginPrompt::Never` works without a terminal. Set `save: true` to write a verified explicit or pasted API key to netrc. The SDK leaves environment keys in the environment and refuses unsafe file updates. Offline mode skips login entirely.

### Sign in with a local browser

Run `cargo add wandb --features browser-login` in the project above and use a server that supports W&B browser sign-in. This flow opens a temporary loopback listener, uses PKCE and writes a refreshable login to the credentials file. Remove higher-priority keys or identity tokens first. Only the initial browser sign-in needs the feature.

```rust,no_run,ignore
fn main() -> wandb::Result<()> {
    let settings = wandb::Settings::for_project("rust-demo");
    wandb::login_with_browser(&settings, |url| {
        eprintln!("Open this URL in a browser on this machine: {url}");
        Ok(())
    })?;
    wandb::init(settings)?.finish()
}
```

The callback must return immediately. Show the consent URL only to the person signing in. The SDK waits up to five minutes for the local browser redirect. Use an API key or identity federation for remote workers.

## Share a service across runs

`wandb::init` starts a service for one run. Reuse a `Session` to avoid starting a process for each trial. Each run has independent settings and its own connection. Leave `WANDB_RUN_ID` unset to generate a fresh ID per trial.

```no_run
use wandb::{Session, Settings};

fn main() -> wandb::Result<()> {
    let session = Session::new()?;
    for seed in [1, 2] {
        let run = session.init_run(Settings {
            run_name: Some(format!("trial-{seed}")),
            ..Settings::for_project("rust-demo").with_config(("seed", seed))
        })?;
        run.log(("score", 0.9))?;
        run.finish()?;
    }
    Ok(())
}
```

## Completion and errors

- Calls block the current thread. In an async program, use a blocking worker.
- A successful `log` means the client wrote to the local socket. Call `finish()` to wait for core to flush, or `finish_with_exit_code(1)` for a failed job. Dropping a run attempts a failed exit and waits briefly for core. Cleanup can block, and errors during drop are only logged.
- `finish` reports connection failures and timeouts. Core can report completion even if the server rejected an individual upload. Check `logs/debug-internal.log` in the run directory if data is missing.
