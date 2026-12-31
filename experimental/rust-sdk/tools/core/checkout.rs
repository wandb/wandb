//! Build the service and monitor from a source checkout. Published target
//! packages unpack prebuilt executables instead.

use std::{env, io, path::PathBuf, process::Command};

fn main() -> io::Result<()> {
    let repo = PathBuf::from(env!("CARGO_MANIFEST_DIR")).join("../../../../..");
    let root = repo.join("core");
    println!("cargo::rerun-if-changed={}", root.display());
    let out = PathBuf::from(env::var_os("OUT_DIR").unwrap());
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
        .arg(out.join("wandb-core"))
        .arg("cmd/wandb-core/main.go")
        .status()?;
    if !status.success() {
        return Err(io::Error::other("failed to build wandb-core from source"));
    }
    // Cargo cannot depend on a binary target on stable Rust. Isolate the
    // checkout build from the parent Cargo process's target directory lock.
    let symon = repo.join("symon");
    for input in ["Cargo.lock", "Cargo.toml", "src"] {
        println!("cargo::rerun-if-changed={}", symon.join(input).display());
    }
    let target = env::var("TARGET").unwrap();
    let dir = out.join("symon");
    let status = Command::new(env::var_os("CARGO").unwrap())
        .current_dir(symon)
        .args([
            "build",
            "--locked",
            "--bin",
            "wandb-symon",
            "--target",
            &target,
        ])
        .arg("--target-dir")
        .arg(&dir)
        // The SDK's clippy invocation must not replace rustc in a separate workspace.
        .env_remove("RUSTC_WORKSPACE_WRAPPER")
        .env_remove("CARGO_ENCODED_RUSTFLAGS")
        .env("CARGO_PROFILE_DEV_DEBUG", "0")
        .status()?;
    if !status.success() {
        return Err(io::Error::other("failed to build wandb-symon from source"));
    }
    let exe = if os == "windows" {
        "wandb-symon.exe"
    } else {
        "wandb-symon"
    };
    std::fs::copy(
        dir.join(target).join("debug").join(exe),
        out.join("wandb-symon"),
    )?;
    Ok(())
}
