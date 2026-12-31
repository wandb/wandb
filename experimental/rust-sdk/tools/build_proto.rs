//! Regenerate the checked-in bindings from the service protocol and its imports.

use std::path::Path;

fn main() -> std::io::Result<()> {
    let manifest = Path::new(env!("CARGO_MANIFEST_DIR"));
    let root = manifest.join("../..").canonicalize()?;
    prost_build::Config::new()
        .out_dir(manifest.join("src"))
        .compile_protos(&[root.join("wandb/proto/wandb_server.proto")], &[root])
}
