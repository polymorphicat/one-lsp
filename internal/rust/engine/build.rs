// Capture the Rust target used to build One LSP. This runs when building the
// server, never on a user's workspace. Do not forward arbitrary environment.
use std::{env, fs, path::PathBuf};

fn main() {
    println!("cargo:rerun-if-changed=build.rs");
    println!(
        "cargo:rustc-env=ONE_RA_TARGET={}",
        env::var("TARGET").unwrap()
    );
    let mut options = Vec::new();
    for (key, value) in env::vars_os() {
        let Some(name) = key.to_str().and_then(|s| s.strip_prefix("CARGO_CFG_")) else {
            continue;
        };
        let name = name.to_ascii_lowercase();
        if matches!(name.as_str(), "unix" | "windows") {
            options.push(name);
        } else if name.starts_with("target_") || name == "panic" {
            for item in value.to_string_lossy().split(',') {
                options.push(format!("{name}={item:?}"));
            }
        }
    }
    options.sort_unstable();
    let out = PathBuf::from(env::var_os("OUT_DIR").unwrap());
    fs::write(out.join("platform.cfg"), options.join("\n")).unwrap();
}
