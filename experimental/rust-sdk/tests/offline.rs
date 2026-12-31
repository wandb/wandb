//! Exercise the public API against a real core, with no network or account.
use std::path::Path;
use std::process::Command;
use wandb::{Error, Mode, Session, Settings, json};

fn offline(root: &Path, id: &str) -> Settings {
    Settings {
        mode: Some(Mode::Offline),
        root_dir: Some(root.into()),
        run_id: Some(id.into()),
        run_name: Some(format!("trial-{id}")),
        config: Some(json!({"batch_size": 8})),
        ..Settings::for_project("rust-test")
    }
}

#[test]
#[ignore = "set WANDB_CORE_PATH to a compatible wandb-core executable"]
fn runs_are_independent_and_outlive_the_session_handle() -> wandb::Result<()> {
    let dir = tempfile::tempdir()?;
    let session = Session::new()?;
    let first = session.init_run(offline(dir.path(), "one"))?;
    let second = session.init_run(offline(dir.path(), "two"))?;
    drop(session);

    assert_eq!(first.name(), "trial-one");
    assert_eq!(first.project(), "rust-test");
    assert_eq!(first.url(), None);
    assert_ne!(first.sync_dir(), second.sync_dir());
    let log = first.sync_dir().join("run-one.wandb");
    first.log([("loss", 0.8), ("accuracy", 0.7)])?;
    second.log(json!({"loss": 0.4}))?;
    let epoch = 2;
    wandb::log!(
        first,
        epoch,
        loss = 1.0 / f64::from(epoch),
        "val/accuracy" = 0.9,
        _timestamp = 1234.5
    )?;
    first.update_config(("seed", 123))?;
    first.update_summary(json!({"eval": {"score": 0.75}}))?;
    let summary = first.summary()?;
    assert_eq!(summary["loss"], 0.5);
    assert_eq!(summary["accuracy"], 0.7);
    assert_eq!(summary["val/accuracy"], 0.9);
    assert_eq!(summary["epoch"], epoch);
    assert_eq!(summary["_step"], 1);
    assert_eq!(summary["_timestamp"], 1234.5);
    assert_eq!(summary["eval"]["score"], 0.75);
    first.finish()?;
    assert!(std::fs::metadata(log)?.len() > 7);

    assert_eq!(second.summary()?["loss"], 0.4);
    let log = second.sync_dir().join("logs/debug-internal.log");
    second.finish_with_exit_code(1)?;
    // The last run also shuts down the service. If teardown overtakes
    // stream removal, core sends this run a second exit.
    let log = std::fs::read_to_string(log)?;
    assert!(!log.contains("already got exit"));
    Ok(())
}

#[test]
#[ignore = "set WANDB_CORE_PATH to a compatible wandb-core executable"]
fn rejected_inputs_and_abandoned_runs_leave_session_usable() -> wandb::Result<()> {
    let dir = tempfile::tempdir()?;
    let session = Session::new()?;
    let mut settings = offline(dir.path(), "invalid");
    settings.config = Some(json!(1));
    assert!(matches!(
        session.init_run(settings),
        Err(Error::InvalidInput(_))
    ));
    let settings = offline(dir.path(), "abandoned");
    assert!(matches!(
        session.authenticate(&settings),
        Err(Error::InvalidInput(_))
    ));
    let run = session.init_run(settings)?;
    assert!(matches!(
        run.log(json!(["loss"])),
        Err(Error::InvalidInput(_))
    ));
    assert!(matches!(
        run.update_config(json!(null)),
        Err(Error::InvalidInput(_))
    ));
    assert!(matches!(
        run.update_summary(json!(1)),
        Err(Error::InvalidInput(_))
    ));
    let path = run.sync_dir().join("run-abandoned.wandb");
    for step in 0..100 {
        wandb::log!(run, step)?;
    }
    drop(run);

    // Inspect the log with core's reader to detect a race between Exit and
    // InformFinish. A nonempty file alone cannot prove the exit was persisted.
    let core = std::env::var_os("WANDB_CORE_PATH").unwrap_or_else(|| "wandb-core".into());
    let output = Command::new(core)
        .args([
            "leet",
            "history",
            "--no-observability",
            "--keys",
            "step",
            "--run-file",
        ])
        .arg(path)
        .output()?;
    assert!(
        output.status.success(),
        "{}",
        String::from_utf8_lossy(&output.stderr)
    );
    let history: wandb::Value = serde_json::from_slice(&output.stdout).unwrap();
    assert_eq!(history["exit_code"], 1);
    assert_eq!(history["rows"][99]["step"], 99);

    let run = session.init_run(offline(dir.path(), "after"))?;
    run.log((String::from("epoch"), 1))?;
    assert_eq!(run.summary()?["epoch"], 1);
    run.finish()
}
