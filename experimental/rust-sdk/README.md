# W&B Rust SDK (experimental)

This synchronous preview logs JSON metrics, config and summary values to online and offline runs. The API may change. It requires Rust 1.88 and a separate `wandb-core` executable on `PATH` or at `WANDB_CORE_PATH`.

From this directory, run `WANDB_MODE=offline cargo run --example basic` to try the SDK without an account. Set `WANDB_API_KEY` for an online run.
