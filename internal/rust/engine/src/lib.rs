//! Thin, in-process bridge. The host supplies the entire virtual file set.
//! No Cargo invocation, filesystem discovery, build script, or macro server.
mod aliases;
mod completion;
mod dispatch;
mod editing;
mod macros;
mod modules;
use cargo_platform::{Cfg, Platform};
use dispatch::Destination;
use line_index::WideEncoding;
use ra_ap_base_db::{
    AbsPathBuf, CrateDisplayName, CrateName, CrateOrigin, CrateWorkspaceData, DependencyBuilder,
    Env, FileSet, SourceRoot, TargetKind, VfsPath,
};
use ra_ap_cfg::CfgOptions;
use ra_ap_hir_expand::change::ChangeWithProcMacros;
use ra_ap_hir_expand::proc_macro::ProcMacrosBuilder;
use ra_ap_ide::{
    Analysis, AnalysisHost, AssistResolveStrategy, CrateGraphBuilder, DiagnosticsConfig, Edition,
    FileId, FilePosition, FileRange, FindAllRefsConfig, GotoDefinitionConfig,
    GotoImplementationConfig, HoverConfig, HoverDocFormat, RaFixtureConfig, Severity, SubstTyLen,
    SymbolKind, TextRange,
};
use ra_ap_intern::Symbol;
use serde::Deserialize;
use serde_json::{Value, json};
use std::{
    collections::{HashMap, HashSet},
    ffi::{CString, c_char},
    panic::{AssertUnwindSafe, catch_unwind},
    ptr,
};
use triomphe::Arc;

#[derive(Deserialize)]
struct File {
    path: String,
    text: String,
    uri: String,
    #[serde(default)]
    sdk_path: Option<String>,
}

#[derive(Deserialize)]
struct BuildOutput {
    #[serde(default)]
    cfg: Vec<String>,
    #[serde(default)]
    env: HashMap<String, String>,
}

#[derive(Deserialize)]
struct Crate {
    build: Option<BuildOutput>,
    root: String,
    name: String,
    edition: String,
    kind: String,
    sdk: bool,
    proc_macro: bool,
    #[serde(default)]
    features: Vec<String>,
    deps: HashMap<String, String>,
}

#[derive(Deserialize)]
struct Project {
    files: Vec<File>,
    crates: Vec<Crate>,
}

#[derive(Deserialize)]
struct Request {
    method: String,
    path: String,
    position: editing::Position,
    range: Option<editing::Range>,
    new_name: Option<String>,
    changes: Option<HashMap<String, String>>,
    include_declaration: bool,
}

pub struct Engine {
    host: AnalysisHost,
    ids: HashMap<String, FileId>,
    uris: Vec<String>,
    conflicts: Option<modules::ModuleConflicts>,
}

static PLATFORM: std::sync::LazyLock<Vec<Cfg>> = std::sync::LazyLock::new(|| {
    include_str!(concat!(env!("OUT_DIR"), "/platform.cfg"))
        .lines()
        .filter_map(|s| s.parse().ok())
        .collect()
});

/// Returns -1 for invalid target selectors, 0 for inactive, 1 for active.
///
/// # Safety
/// The caller must provide a readable byte slice for the duration of the call.
#[unsafe(no_mangle)]
pub unsafe extern "C" fn one_ra_target(data: *const u8, len: usize) -> i32 {
    catch_unwind(|| {
        if len == 0 || len > 4096 {
            return None;
        }
        let selector =
            std::str::from_utf8(unsafe { std::slice::from_raw_parts(data, len) }).ok()?;
        if selector.matches('(').count() > 64 {
            return None;
        }
        let target = selector.parse::<Platform>().ok()?;
        Some(i32::from(target.matches(env!("ONE_RA_TARGET"), &PLATFORM)))
    })
    .ok()
    .flatten()
    .unwrap_or(-1)
}

fn config(sdk: bool) -> CfgOptions {
    let mut cfg = CfgOptions::default();
    for item in PLATFORM.iter() {
        match item {
            Cfg::Name(name) => cfg.insert_atom(Symbol::intern(name.as_str())),
            Cfg::KeyPair(key, value) => {
                // Stable cargo omits the internal load/store cfg used by
                // libcore. A supported CAS width also supports loads/stores.
                // Do not assume the converse for targets without CAS.
                if sdk && key.as_str() == "target_has_atomic" {
                    cfg.insert_atom(Symbol::intern("target_has_atomic_load_store"));
                    cfg.insert_key_value(
                        Symbol::intern("target_has_atomic_load_store"),
                        Symbol::intern(value),
                    );
                }
                cfg.insert_key_value(Symbol::intern(key.as_str()), Symbol::intern(value))
            }
        }
    }
    cfg
}

impl Engine {
    fn new(project: Project) -> Option<Self> {
        let mut host = AnalysisHost::new(Some(64));
        host.raw_database_mut().enable_proc_attr_macros();
        let mut change = ChangeWithProcMacros::default();
        let (mut local, mut sdk) = (FileSet::default(), FileSet::default());
        let mut registry = std::collections::BTreeMap::<String, FileSet>::new();
        let mut ids = HashMap::new();
        let mut uris = Vec::new();
        let mut sdk_bytes = 0;
        let mut proc_macros = ProcMacrosBuilder::default();
        let mut templates = HashMap::new();
        for krate in &project.crates {
            if krate.proc_macro
                && let Some(root) = project.files.iter().find(|f| f.path == krate.root)
            {
                templates.insert(krate.root.clone(), macros::extract(&root.text));
            }
        }
        for mut file in project.files {
            let id = FileId::from_raw(uris.len().try_into().ok()?);
            let set = if let Some(path) = file.sdk_path {
                // Only the host constructs SDK paths. Avoid serializing a
                // second copy of rust-src through Go and serde_json.
                use std::io::Read;
                let f = std::fs::File::open(path).ok()?;
                let budget = (48 << 20) - sdk_bytes;
                f.take(budget + 1).read_to_string(&mut file.text).ok()?;
                if file.text.len() as u64 > budget {
                    return None;
                }
                sdk_bytes += file.text.len() as u64;
                &mut sdk
            } else if let Some(rest) = file.path.strip_prefix("/registry/") {
                // Keep verified, immutable dependencies out of local reverse
                // searches. A relative module path cannot cross package roots.
                let (package, _) = rest.split_once('/')?;
                registry.entry(package.to_owned()).or_default()
            } else {
                &mut local
            };
            set.insert(id, VfsPath::new_virtual_path(file.path.clone()));
            if ids.insert(file.path, id).is_some() {
                return None;
            }
            uris.push(file.uri);
            change.change_file(id, Some(file.text));
        }
        let mut roots = vec![SourceRoot::new_local(local), SourceRoot::new_library(sdk)];
        roots.extend(registry.into_values().map(SourceRoot::new_library));
        let conflicts = modules::ModuleConflicts::find(&ids, &roots);
        change.set_roots(roots);
        let mut graph = CrateGraphBuilder::default();
        let mut crates = HashMap::new();
        let workspace = Arc::new(CrateWorkspaceData {
            target: Err("target layout not supplied".into()),
            toolchain: None,
        });
        let cwd = Arc::new(AbsPathBuf::assert_utf8(
            if cfg!(windows) { "C:/" } else { "/" }.into(),
        ));
        for krate in &project.crates {
            let name = CrateDisplayName::from_canonical_name(&krate.name);
            let origin = if krate.sdk {
                CrateOrigin::Lang(krate.name.as_str().into())
            } else if krate.root.starts_with("/registry/") {
                CrateOrigin::Library {
                    repo: None,
                    name: Symbol::intern(&krate.name),
                }
            } else {
                CrateOrigin::Local {
                    repo: None,
                    name: Some(Symbol::intern(&krate.name)),
                }
            };
            let kind = match krate.kind.as_str() {
                "bin" => TargetKind::Bin,
                "test" => TargetKind::Test,
                "bench" => TargetKind::Bench,
                "example" => TargetKind::Example,
                _ => TargetKind::Lib {
                    is_proc_macro: krate.proc_macro,
                },
            };
            let mut options = config(krate.sdk);
            let mut env = Env::default();
            if let Some(build) = &krate.build {
                for item in &build.cfg {
                    match item.parse::<Cfg>().ok()? {
                        Cfg::Name(key) => options.insert_atom(Symbol::intern(key.as_str())),
                        Cfg::KeyPair(key, value) => options
                            .insert_key_value(Symbol::intern(key.as_str()), Symbol::intern(&value)),
                    }
                }
                for (key, value) in &build.env {
                    env.set(key, value.clone());
                }
            }
            if matches!(kind, TargetKind::Test | TargetKind::Bench) {
                options.insert_atom(Symbol::intern("test"));
            }
            for feature in &krate.features {
                options.insert_key_value(Symbol::intern("feature"), Symbol::intern(feature));
            }
            let id = graph.add_crate_root(
                *ids.get(&krate.root)?,
                krate.edition.parse().unwrap_or(Edition::CURRENT),
                Some(name),
                None,
                options,
                None,
                env,
                origin,
                vec![],
                kind,
                cwd.clone(),
                workspace.clone(),
            );
            if let Some(macros) = templates.remove(&krate.root) {
                proc_macros.insert(id, Ok(macros));
            }
            if crates.insert(&krate.root, id).is_some() {
                return None;
            }
        }
        for krate in &project.crates {
            for (name, root) in &krate.deps {
                let id = *crates.get(root)?;
                let name = CrateName::normalize_dashes(name);
                let dep = if root.starts_with("/sdk/") {
                    // Ordinary libraries use an explicit extern crate declaration.
                    let prelude = krate.proc_macro || !root.starts_with("/sdk/proc_macro/");
                    DependencyBuilder::with_prelude(name, id, prelude, true)
                } else {
                    DependencyBuilder::new(name, id)
                };
                graph.add_dep(crates[&krate.root], dep).ok()?;
            }
        }
        change.set_crate_graph(graph);
        change.set_proc_macros(proc_macros);
        host.apply_change(change);
        if let Some(choices) = &conflicts {
            choices.apply(&mut host);
        }
        Some(Self {
            host,
            ids,
            uris,
            conflicts,
        })
    }

    fn query(&mut self, q: Request) -> Option<Value> {
        if let Some(edits) = q.changes {
            let mut change = ChangeWithProcMacros::default();
            for (path, text) in edits {
                change.change_file(*self.ids.get(&path)?, Some(text));
            }
            if let Some(choices) = &self.conflicts {
                choices.restore(&mut change);
            }
            self.host.apply_change(change);
            if let Some(choices) = &self.conflicts {
                choices.apply(&mut self.host);
            }
        }
        let file_id = *self.ids.get(&q.path)?;
        let analysis = self.host.analysis();
        if q.method == "textDocument/diagnostic" {
            let cfg = DiagnosticsConfig {
                style_lints: false,
                proc_attr_macros_enabled: true,
                snippet_cap: None,
                ..DiagnosticsConfig::test_sample()
            };
            let mut items = analysis
                .full_diagnostics(&cfg, AssistResolveStrategy::None, file_id)
                .ok()?;
            let mut out = Vec::new();
            items.sort_by(|a, b| {
                (
                    a.range.range.start(),
                    a.range.range.end(),
                    a.code.as_str(),
                    &a.message,
                )
                    .cmp(&(
                        b.range.range.start(),
                        b.range.range.end(),
                        b.code.as_str(),
                        &b.message,
                    ))
            });
            let mut seen = HashSet::new();
            for d in items {
                if d.range.file_id != file_id || d.severity == Severity::Allow {
                    continue;
                }
                if !seen.insert((d.range.range, d.code.as_str().to_owned(), d.message.clone())) {
                    continue;
                }
                let severity = match d.severity {
                    Severity::Error => 1,
                    Severity::Warning => 2,
                    _ => 3,
                };
                let range = span(&analysis, file_id, d.range.range)?;
                out.push(json!({"severity":severity,"range":range,"message":d.message,"code":d.code.as_str(),"source":"one-lsp/rust-analyzer"}));
                if out.len() >= 100 {
                    break;
                }
            }
            let detached = analysis.crates_for(file_id).ok()?.is_empty();
            return Some(json!({"items":out,"detached":detached}));
        }
        let lines = analysis.file_line_index(file_id).ok()?;
        if q.method == "textDocument/inlayHint" {
            return editing::hints(&analysis, file_id, &lines, q.range?);
        }
        let Some(offset) = q.position.offset(&lines) else {
            return Some(Value::Null);
        };
        let pos = FilePosition { file_id, offset };
        match q.method.as_str() {
            "textDocument/prepareRename" | "textDocument/rename" => {
                self.method_rename(&analysis, pos, q.new_name.as_deref())
            }
            "oneLsp/expandMacro" | "rust-analyzer/expandMacro" => {
                let Some(m) = analysis.expand_macro(pos).ok()? else {
                    return Some(Value::Null);
                };
                if m.expansion.len() > 512 * 1024 {
                    return None;
                }
                Some(json!({"name":m.name,"expansion":m.expansion}))
            }
            "textDocument/completion" => completion::complete(&analysis, pos, &lines),
            "textDocument/references" => {
                let cfg = FindAllRefsConfig {
                    search_scope: None,
                    ra_fixture: RaFixtureConfig::default(),
                    exclude_imports: false,
                    exclude_tests: false,
                };
                let Some(mut results) = analysis.find_all_refs(pos, &cfg).ok()? else {
                    return Some(Value::Null);
                };
                let sema = ra_ap_hir::Semantics::new(self.host.raw_database());
                if let [result] = results.as_slice()
                    && let Some(decl) = result.declaration.as_ref()
                    && let Some(tr) = dispatch::blanket_trait_method(&sema, &decl.nav)
                {
                    match dispatch::destination(&sema, pos) {
                        Destination::Known => {}
                        Destination::Missing => return Some(json!([])),
                        Destination::Unspecified => {
                            let trait_pos = FilePosition {
                                file_id: tr.file_id,
                                offset: tr.range.start(),
                            };
                            results = analysis
                                .find_all_refs(trait_pos, &cfg)
                                .ok()?
                                .unwrap_or_default();
                        }
                    }
                }
                let others = aliases::additional(&sema, pos, |nav| {
                    results.iter().any(|r| {
                        r.declaration
                            .as_ref()
                            .is_some_and(|d| aliases::same(&d.nav, nav))
                    })
                });
                for target in others {
                    let site = FilePosition {
                        file_id: target.file_id,
                        offset: target.focus_or_full_range().start(),
                    };
                    results.extend(analysis.find_all_refs(site, &cfg).ok()?.unwrap_or_default());
                }
                let mut refs = Vec::new();
                for r in results {
                    let field = r
                        .declaration
                        .as_ref()
                        .is_some_and(|d| d.nav.kind == Some(SymbolKind::Field));
                    if field && dispatch::field_as_method(&sema, pos) {
                        continue;
                    }
                    let blanket = r.declaration.as_ref().is_some_and(|decl| {
                        dispatch::blanket_trait_method(&sema, &decl.nav).is_some()
                    });
                    aliases::extend(&sema, &r, &mut refs);
                    if q.include_declaration
                        && let Some(decl) = r.declaration
                    {
                        refs.push((decl.nav.file_id, decl.nav.focus_or_full_range()));
                    }
                    for (id, ranges) in r.references {
                        for (range, _) in ranges {
                            let site = FilePosition {
                                file_id: id,
                                offset: range.start(),
                            };
                            if field && dispatch::field_as_method(&sema, site) {
                                continue;
                            }
                            if !blanket || dispatch::destination(&sema, site) == Destination::Known
                            {
                                refs.push((id, range));
                            }
                        }
                    }
                }
                refs.sort_unstable_by_key(|(id, r)| (id.index(), r.start(), r.end()));
                refs.dedup();
                let mut out = Vec::new();
                for (id, range) in refs {
                    out.push(json!({"uri":self.uris.get(id.index() as usize)?,"range":span(&analysis,id,range)?}));
                }
                Some(Value::Array(out))
            }
            "textDocument/signatureHelp" => {
                let Some(h) = analysis.signature_help(pos).ok()? else {
                    return Some(Value::Null);
                };
                let labels: Vec<_> = h.parameter_labels().map(|p| json!({"label":p})).collect();
                Some(
                    json!({"signatures":[{"label":h.signature,"parameters":labels}],"activeSignature":0,"activeParameter":h.active_parameter}),
                )
            }
            "textDocument/hover" => {
                let cfg = HoverConfig {
                    links_in_hover: false,
                    memory_layout: None,
                    documentation: true,
                    keywords: false,
                    format: HoverDocFormat::Markdown,
                    max_trait_assoc_items_count: Some(5),
                    max_fields_count: Some(5),
                    max_enum_variants_count: Some(5),
                    max_subst_ty_len: SubstTyLen::Unlimited,
                    show_drop_glue: false,
                    ra_fixture: RaFixtureConfig::default(),
                };
                let Some(h) = analysis
                    .hover(
                        &cfg,
                        FileRange {
                            file_id,
                            range: TextRange::empty(offset),
                        },
                    )
                    .ok()?
                else {
                    return Some(Value::Null);
                };
                Some(
                    json!({"contents":{"kind":"markdown","value":h.info.markup.to_string()},"range":span(&analysis,file_id,h.range)?}),
                )
            }
            method => {
                let targets = match method {
                    "textDocument/typeDefinition" => analysis.goto_type_definition(pos),
                    "textDocument/implementation" => analysis.goto_implementation(
                        &GotoImplementationConfig {
                            filter_adjacent_derive_implementations: true,
                        },
                        pos,
                    ),
                    "textDocument/declaration" => analysis.goto_declaration(
                        pos,
                        &GotoDefinitionConfig {
                            ra_fixture: RaFixtureConfig::default(),
                        },
                    ),
                    "textDocument/definition" => analysis.goto_definition(
                        pos,
                        &GotoDefinitionConfig {
                            ra_fixture: RaFixtureConfig::default(),
                        },
                    ),
                    _ => return None,
                }
                .ok()?;
                let sema = ra_ap_hir::Semantics::new(self.host.raw_database());
                let mut items = targets.map(|ts| ts.info).unwrap_or_default();
                if matches!(
                    method,
                    "textDocument/definition" | "textDocument/declaration"
                ) && !items.is_empty()
                {
                    let others = aliases::additional(&sema, pos, |nav| {
                        items.iter().any(|item| aliases::same(item, nav))
                    });
                    items.extend(others);
                }
                let mut out = Vec::new();
                for item in items {
                    if matches!(
                        method,
                        "textDocument/definition" | "textDocument/declaration"
                    ) && matches!(item.kind, Some(SymbolKind::Module | SymbolKind::CrateRoot))
                        && dispatch::module_as_callee(&sema, pos)
                    {
                        continue;
                    }
                    if method == "textDocument/definition"
                        && item.kind == Some(SymbolKind::Field)
                        && dispatch::field_as_method(&sema, pos)
                    {
                        continue;
                    }
                    let mut target = FileRange {
                        file_id: item.file_id,
                        range: item.focus_or_full_range(),
                    };
                    if method == "textDocument/definition"
                        && let Some(tr) = dispatch::blanket_trait_method(&sema, &item)
                    {
                        match dispatch::destination(&sema, pos) {
                            Destination::Known => {}
                            Destination::Missing => continue,
                            Destination::Unspecified => target = tr,
                        }
                    }
                    let uri = self.uris.get(target.file_id.index() as usize)?;
                    if !uri.is_empty() {
                        out.push(
                            json!({"uri":uri,"range":span(&analysis,target.file_id,target.range)?}),
                        );
                    }
                }
                Some(Value::Array(out))
            }
        }
    }
}

fn span(analysis: &Analysis, id: FileId, range: TextRange) -> Option<Value> {
    let lines = analysis.file_line_index(id).ok()?;
    line_span(&lines, range)
}

fn line_span(lines: &line_index::LineIndex, range: TextRange) -> Option<Value> {
    let pos = |offset| {
        let p = lines.to_wide(WideEncoding::Utf16, lines.try_line_col(offset)?)?;
        Some(json!({"line":p.line,"character":p.col}))
    };
    Some(json!({"start":pos(range.start())?,"end":pos(range.end())?}))
}

// Safety contract for the C ABI: input slices are valid only for the call.
// Each connection exclusively owns its instance, with no concurrent calls.
// A failed query invalidates the instance. Panics cannot unwind across cgo.

/// # Safety
/// The caller provides a non-null, readable buffer of `len` bytes for
/// this call. A non-null result is owned by the caller until `one_ra_drop`.
#[unsafe(no_mangle)]
pub unsafe extern "C" fn one_ra_new(data: *const u8, len: usize) -> *mut Engine {
    catch_unwind(|| {
        let project =
            serde_json::from_slice(unsafe { std::slice::from_raw_parts(data, len) }).ok()?;
        Engine::new(project).map(|db| Box::into_raw(Box::new(db)))
    })
    .ok()
    .flatten()
    .unwrap_or(ptr::null_mut())
}

/// # Safety
/// `db` must be live and exclusively borrowed for this call. The input
/// buffer must be non-null and readable for `len` bytes. Free each non-null
/// result once with `one_ra_free_text`.
#[unsafe(no_mangle)]
pub unsafe extern "C" fn one_ra_query(db: *mut Engine, data: *const u8, len: usize) -> *mut c_char {
    catch_unwind(AssertUnwindSafe(|| {
        let q = serde_json::from_slice(unsafe { std::slice::from_raw_parts(data, len) }).ok()?;
        let v = unsafe { &mut *db }.query(q)?;
        Some(CString::new(serde_json::to_vec(&v).ok()?).ok()?.into_raw())
    }))
    .ok()
    .flatten()
    .unwrap_or(ptr::null_mut())
}

/// # Safety
/// `s` must be the original, unmodified non-null result of `one_ra_query`
/// and must not have been freed or be accessed after this call.
#[unsafe(no_mangle)]
pub unsafe extern "C" fn one_ra_free_text(s: *mut c_char) {
    drop(unsafe { CString::from_raw(s) })
}

/// # Safety
/// `db` must be a non-null instance from `one_ra_new`. No pending or
/// subsequent call may use it, including another drop.
#[unsafe(no_mangle)]
pub unsafe extern "C" fn one_ra_drop(db: *mut Engine) {
    let _ = catch_unwind(|| drop(unsafe { Box::from_raw(db) }));
}

// A process-wide gauge of live Rust allocations. RSS also includes mapped
// code, fragmentation and allocator caches, while Go's heap omits Rust.
use std::alloc::{GlobalAlloc, Layout, System};
use std::sync::atomic::{AtomicUsize, Ordering::Relaxed};

struct CountingAllocator;
static LIVE: AtomicUsize = AtomicUsize::new(0);

#[global_allocator]
static ALLOCATOR: CountingAllocator = CountingAllocator;

// SAFETY: forward the original layouts/pointers to the system allocator.
// The counter never allocates or changes the allocation's layout.
unsafe impl GlobalAlloc for CountingAllocator {
    unsafe fn alloc(&self, layout: Layout) -> *mut u8 {
        let result = unsafe { System.alloc(layout) };
        if !result.is_null() {
            LIVE.fetch_add(layout.size(), Relaxed);
        }
        result
    }
    unsafe fn alloc_zeroed(&self, layout: Layout) -> *mut u8 {
        let result = unsafe { System.alloc_zeroed(layout) };
        if !result.is_null() {
            LIVE.fetch_add(layout.size(), Relaxed);
        }
        result
    }
    unsafe fn dealloc(&self, ptr: *mut u8, layout: Layout) {
        unsafe { System.dealloc(ptr, layout) };
        LIVE.fetch_sub(layout.size(), Relaxed);
    }
    unsafe fn realloc(&self, ptr: *mut u8, layout: Layout, size: usize) -> *mut u8 {
        let result = unsafe { System.realloc(ptr, layout, size) };
        if !result.is_null() {
            LIVE.fetch_add(size.wrapping_sub(layout.size()), Relaxed);
        }
        result
    }
}

#[unsafe(no_mangle)]
pub extern "C" fn one_ra_live_bytes() -> usize {
    LIVE.load(Relaxed)
}
