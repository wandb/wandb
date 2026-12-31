//! Unpack the service at compile time so launching it requires no decompressor.

use std::env;
use std::fs::File;
use std::io::{self, BufReader, BufWriter};
use std::path::PathBuf;

fn main() -> io::Result<()> {
    println!("cargo::rerun-if-changed=wandb-core.xz");
    let out = PathBuf::from(env::var_os("OUT_DIR").unwrap());
    let input = BufReader::new(File::open("wandb-core.xz")?);
    let mut decoder = lzma_rust2::XzReader::new(input, false);
    let mut output = BufWriter::new(File::create(out.join("wandb-core"))?);
    io::copy(&mut decoder, &mut output)?;
    io::Write::flush(&mut output)
}
