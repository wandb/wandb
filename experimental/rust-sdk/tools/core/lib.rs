//! Platform-specific executable for the experimental W&B Rust SDK.

/// The executable for this target, ready to write to a private directory.
pub static BINARY: &[u8] = include_bytes!(concat!(env!("OUT_DIR"), "/wandb-core"));

/// The system monitor launched by the service.
pub static SYMON: &[u8] = include_bytes!(concat!(env!("OUT_DIR"), "/wandb-symon"));
