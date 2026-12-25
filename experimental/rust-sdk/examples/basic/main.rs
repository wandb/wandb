//! Basic usage of the W&B Rust SDK: authenticate, then create a run and
//! log config, metrics, and summary values to it.
//!
//! Run with: cargo run --example basic

use wandb::{Mode, Session, Settings};

fn main() -> wandb::Result<()> {
    let settings = Settings {
        run_tags: Some(vec!["rust".to_string(), "example".to_string()]),
        ..Settings::for_project("rust").with_config(("batch_size", 64))
    };
    let session = Session::new()?;

    // Verify the configured credentials (offline mode needs no credentials).
    if settings.mode()? == Mode::Online {
        let entity = session.authenticate(&settings)?;
        println!("Logged in with default entity: {entity}");
    }

    let run = session.init_run(settings)?;
    if let Some(url) = run.url() {
        println!("Run URL: {url}");
    } else {
        println!("Offline run: {}", run.sync_dir().display());
    }
    run.update_config(("learning_rate", 3e-4))?;

    for epoch in 1..=4 {
        let loss = 1.0 / f64::from(epoch);
        let recall = 1.0 - 0.5 / f64::from(epoch);
        wandb::log!(run, epoch, loss, recall)?;
    }

    run.update_summary(("best_recall", 0.875))?;
    println!("Final summary: {}", run.summary()?);

    run.finish()
}
