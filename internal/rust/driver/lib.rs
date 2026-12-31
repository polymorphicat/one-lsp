//! Version-specific, optional in-process rustc analysis. Built only with a
//! matching rustc-dev component. No entry point for a command line or Cargo.
#![feature(rustc_private)]
extern crate rustc_driver;
extern crate rustc_errors;
extern crate rustc_interface;
extern crate rustc_lexer;
extern crate rustc_middle;
extern crate rustc_span;

use rustc_driver::{Callbacks, Compilation};
use rustc_errors::{
    emitter::{ColorConfig, HumanReadableErrorType},
    json::JsonEmitter,
};
use rustc_interface::interface;
use rustc_lexer::{FrontmatterAllowed, TokenKind, tokenize};
use rustc_middle::ty::TyCtxt;
use rustc_span::source_map::FileLoader;
use std::{
    collections::HashMap,
    ffi::{CString, c_char},
    io::{self, Write},
    panic::catch_unwind,
    path::{Path, PathBuf},
    sync::{Arc, Mutex},
};

#[derive(Clone, Default)]
struct Output(Arc<Mutex<Vec<u8>>>);
impl Write for Output {
    fn write(&mut self, data: &[u8]) -> io::Result<usize> {
        let mut buf = self.0.lock().unwrap();
        if buf.len() + data.len() <= 4 << 20 {
            buf.extend_from_slice(data)
        }
        Ok(data.len())
    }
    fn flush(&mut self) -> io::Result<()> {
        Ok(())
    }
}

struct Files(HashMap<PathBuf, String>);
impl FileLoader for Files {
    fn file_exists(&self, p: &Path) -> bool {
        self.0.contains_key(p)
    }
    fn read_file(&self, p: &Path) -> io::Result<String> {
        self.0
            .get(p)
            .cloned()
            .ok_or_else(|| io::ErrorKind::NotFound.into())
    }
    fn read_binary_file(&self, p: &Path) -> io::Result<Arc<[u8]>> {
        self.read_file(p).map(|s| s.as_bytes().into())
    }
    fn current_directory(&self) -> io::Result<PathBuf> {
        Ok("/src".into())
    }
}
struct Check {
    files: Files,
    output: Output,
    metadata: bool,
}
impl Callbacks for Check {
    fn config(&mut self, c: &mut interface::Config) {
        c.file_loader = Some(Box::new(Files(std::mem::take(&mut self.files.0))));
        let out = self.output.clone();
        c.psess_created = Some(Box::new(move |sess| {
            let emitter = JsonEmitter::new(
                Box::new(out),
                Some(sess.clone_source_map()),
                false,
                HumanReadableErrorType {
                    short: true,
                    unicode: false,
                },
                ColorConfig::Never,
            );
            sess.dcx().set_emitter(Box::new(emitter));
        }));
    }
    fn after_analysis<'tcx>(&mut self, _: &interface::Compiler, _: TyCtxt<'tcx>) -> Compilation {
        if self.metadata {
            Compilation::Continue
        } else {
            Compilation::Stop
        }
    }
}

// rustc's built-in env macros read process-global state, even with a custom
// FileLoader. Reject those identifiers, including imports and raw names.
// Literals and comments are not macro references.
fn references_environment(source: &str) -> bool {
    if !source.contains("env") {
        return false;
    }
    let mut start = 0;
    for token in tokenize(source, FrontmatterAllowed::No) {
        let end = start + token.len as usize;
        if matches!(token.kind, TokenKind::Ident | TokenKind::RawIdent)
            && matches!(
                &source[start..end],
                "env" | "option_env" | "r#env" | "r#option_env"
            )
        {
            return true;
        }
        start = end;
    }
    false
}

// Fields are constructed by the Go project loader, never read as arguments
// from a manifest. Only dependencies can write metadata, in a private temp dir.
fn run(input: &[u8]) -> Option<CString> {
    let mut fields = std::str::from_utf8(input).ok()?.split_terminator('\0');
    let root = fields.next()?;
    let edition = fields.next()?;
    let name = fields.next()?;
    let kind = fields.next()?;
    let output = fields.next()?;
    let sysroot = env!("ONE_LSP_SYSROOT");
    if !Path::new(sysroot).is_dir()
        || !root.starts_with('/')
        || !matches!(edition, "2015" | "2018" | "2021" | "2024")
        || !matches!(kind, "bin" | "lib" | "test" | "bench" | "example")
    {
        return None;
    }
    let mut args = vec![
        "one-lsp".to_string(),
        format!("--sysroot={sysroot}"),
        format!("--edition={edition}"),
        format!("--crate-name={name}"),
        format!("--crate-type={}", if kind == "lib" { "lib" } else { "bin" }),
        "--cap-lints=allow".into(),
        "--error-format=json".into(),
    ];
    if matches!(kind, "test" | "bench") {
        args.push("--test".into());
    }
    if output.is_empty() {
        args.push("--emit=metadata".into())
    } else {
        args.push(format!("--emit=metadata={output}"))
    }
    for dep in fields.by_ref() {
        if dep.is_empty() {
            break;
        }
        if let Some((_, file)) = dep.split_once('=')
            && let Some(dir) = Path::new(file).parent()
        {
            args.push(format!("-Ldependency={}", dir.display()));
        }
        args.push(format!("--extern={dep}"));
    }
    for feature in fields.by_ref() {
        if feature.is_empty() {
            break;
        }
        args.push(format!("--cfg=feature=\"{feature}\""));
    }
    let mut debug_assertions = false;
    for option in fields.by_ref() {
        if option.is_empty() {
            break;
        }
        if option == "debug_assertions" {
            debug_assertions = true;
        } else {
            args.push(format!("--cfg={option}"));
        }
    }
    args.push(format!("-Cdebug-assertions={debug_assertions}"));
    args.push(root.to_owned());
    let mut files = HashMap::new();
    while let Some(path) = fields.next() {
        let text = fields.next()?;
        if references_environment(text) {
            return CString::new("unsupportedInput").ok();
        }
        files.insert(PathBuf::from(path), text.to_owned());
    }
    let out = Output::default();
    let mut cb = Check {
        files: Files(files),
        output: out.clone(),
        metadata: !output.is_empty(),
    };
    let res = rustc_driver::catch_fatal_errors(|| rustc_driver::run_compiler(&args, &mut cb));
    let mut buf = out.0.lock().ok()?;
    if res.is_err() && buf.is_empty() {
        return None;
    }
    CString::new(std::mem::take(&mut *buf)).ok()
}

// SAFETY: the caller keeps input live for the duration of this call and frees
// the result exactly once via one_borrow_drop in this same library.
#[unsafe(no_mangle)]
pub unsafe extern "C" fn one_borrow_check_v2(data: *const u8, size: usize) -> *mut c_char {
    let input = unsafe { std::slice::from_raw_parts(data, size) };
    catch_unwind(|| run(input))
        .ok()
        .flatten()
        .map(CString::into_raw)
        .unwrap_or(std::ptr::null_mut())
}
#[unsafe(no_mangle)]
pub unsafe extern "C" fn one_borrow_drop(s: *mut c_char) {
    drop(unsafe { CString::from_raw(s) })
}
