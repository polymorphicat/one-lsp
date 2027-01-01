//! rustc rejects an implicit module when both forms of its source
//! exist (E0761). Name resolution for an incomplete program may still
//! pick one of them. Keep both files editable but do not expose a guessed
//! branch to other modules, including through re-exports.
use ra_ap_base_db::{FileSet, SourceRoot};
use ra_ap_hir::{Module, Semantics};
use ra_ap_hir_expand::attrs::expand_cfg_attr;
use ra_ap_hir_expand::change::ChangeWithProcMacros;
use ra_ap_ide::{AnalysisHost, FileId, RootDatabase};
use ra_ap_syntax::ast::HasAttrs;
use std::collections::{HashMap, HashSet};
use std::ops::ControlFlow;

pub(super) struct ModuleConflicts {
    roots: Vec<SourceRoot>,
    pairs: Vec<[FileId; 2]>,
}

impl ModuleConflicts {
    // A normal workspace needs no extra copy or semantic pass.
    pub(super) fn find(ids: &HashMap<String, FileId>, roots: &[SourceRoot]) -> Option<Self> {
        let pairs = ids
            .iter()
            .filter_map(|(path, &index)| {
                let stem = path.strip_suffix("/mod.rs")?;
                if !stem.starts_with("/src/") {
                    return None;
                }
                let &flat = ids.get(&format!("{stem}.rs"))?;
                Some([flat, index])
            })
            .collect::<Vec<_>>();
        (!pairs.is_empty()).then(|| Self {
            pairs,
            roots: roots.to_vec(),
        })
    }

    // A changed #[path] or cfg can make the files reachable again.
    pub(super) fn restore(&self, change: &mut ChangeWithProcMacros) {
        change.set_roots(self.roots.clone());
    }

    pub(super) fn apply(&self, host: &mut AnalysisHost) {
        let sema = Semantics::new(host.raw_database());
        let mut ambiguous = HashSet::new();
        for pair in &self.pairs {
            if pair
                .iter()
                .any(|&id| sema.file_to_module_defs(id).any(|m| implicit(&sema, m)))
            {
                ambiguous.extend(pair.iter().copied());
            }
        }
        if ambiguous.is_empty() {
            return;
        }
        let (mut local, mut detached) = (FileSet::default(), FileSet::default());
        for id in self.roots[0].iter() {
            let set = if ambiguous.contains(&id) {
                &mut detached
            } else {
                &mut local
            };
            set.insert(id, self.roots[0].path_for_file(&id).unwrap().clone());
        }
        let mut roots = self.roots.clone();
        roots[0] = SourceRoot::new_local(local);
        roots.push(SourceRoot::new_local(detached));
        let mut change = ChangeWithProcMacros::default();
        change.set_roots(roots);
        host.apply_change(change);
    }
}

// Crate roots have no mod declaration. An explicit path, including one
// selected by cfg_attr, chooses its own file without the conventional search.
fn implicit(sema: &Semantics<'_, RootDatabase>, module: Module) -> bool {
    let Some(decl) = module.declaration_source(sema.db) else {
        return false;
    };
    expand_cfg_attr(
        decl.value.attrs(),
        || module.krate(sema.db).cfg(sema.db),
        |meta, _| {
            if meta.simple_name().as_deref() == Some("path") {
                ControlFlow::Break(())
            } else {
                ControlFlow::Continue(())
            }
        },
    )
    .is_none()
}
