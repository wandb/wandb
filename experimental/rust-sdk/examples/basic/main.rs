//! Basic usage of the W&B Rust SDK: authenticate, then create a run and
//! log config, metrics, and summary values to it.
//!
//! Run with: cargo run --example basic

use wandb::{Mode, Session, Settings, json};

fn main() -> wandb::Result<()> {
    let settings = Settings {
        config: Some(json!({"batch_size": 64})),
        run_tags: Some(vec!["r".to_string(), "ust".to_string()]),
        ..Settings::for_project("rust")
    };
    let verify_key = settings.mode()? == Mode::Online && settings.identity_token_file().is_none();
    let session = Session::new()?;

    // Verify the API key (offline mode needs no credentials).
    if verify_key {
        let entity = session.authenticate(&settings)?;
        println!("Logged in with default entity: {entity}");
    }

    let run = session.init_run(settings)?;
    if let Some(url) = run.url() {
        println!("Run URL: {url}");
    } else {
        println!("Offline run: {}", run.sync_dir().display());
    }
    run.update_config(json!({"learning_rate": 3e-4}))?;

    for epoch in 1..=4 {
        run.log(json!({
            "loss": 1.0 / f64::from(epoch),
            "recall": 1.0 - 0.5 / f64::from(epoch),
            "epoch": epoch,
        }))?;
    }

    run.update_summary(json!({"best_recall": 0.875}))?;
    println!("Final summary: {}", run.summary()?);

    run.finish()
}
