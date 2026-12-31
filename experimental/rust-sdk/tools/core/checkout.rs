//! Build the matching service from a source checkout. The published target
//! packages use build.rs instead, which unpacks a prebuilt executable.

use std::{env, io, path::PathBuf, process::Command};

fn main() -> io::Result<()> {
    let root = PathBuf::from(env!("CARGO_MANIFEST_DIR")).join("../../../../../core");
    println!("cargo::rerun-if-changed={}", root.display());
    let out = PathBuf::from(env::var_os("OUT_DIR").unwrap()).join("wandb-core");
    let os = env::var("CARGO_CFG_TARGET_OS").unwrap();
    let arch = env::var("CARGO_CFG_TARGET_ARCH").unwrap();
    let status = Command::new("go")
        .current_dir(root)
        .env("GOOS", if os == "macos" { "darwin" } else { &os })
        .env("GOARCH", if arch == "aarch64" { "arm64" } else { "amd64" })
        .env("CGO_ENABLED", "0")
        .args([
            "build",
            "-mod=vendor",
            "-trimpath",
            "-ldflags=-s -w",
            "-tags",
            "disable_grpc_modules grpcnotrace arrow_json_stdlib",
            "-o",
        ])
        .arg(out)
        .arg("cmd/wandb-core/main.go")
        .status()?;
    if !status.success() {
        return Err(io::Error::other("failed to build wandb-core from source"));
    }
    Ok(())
}
