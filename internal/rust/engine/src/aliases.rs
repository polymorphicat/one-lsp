//! A Rust import can have two effects. It can bind a new spelling to an
//! item and it can bind different items in the type and value namespaces.
use ra_ap_hir::{ScopeDef, Semantics};
use ra_ap_ide::{
    FileId, FilePosition, NavigationTarget, ReferenceSearchResult, RootDatabase, SymbolKind,
    TextRange, TryToNav,
};
use ra_ap_ide_db::{
    defs::{Definition, NameClass},
    search::ReferenceCategory,
};
use ra_ap_syntax::{
    AstNode, algo,
    ast::{self, HasName},
};
use std::collections::HashSet;

type Site = (FileId, TextRange);

fn leaf(sema: &Semantics<'_, RootDatabase>, pos: FilePosition) -> Option<ast::UseTree> {
    let file = sema.parse_guess_edition(pos.file_id);
    let tree = algo::find_node_at_offset::<ast::UseTree>(file.syntax(), pos.offset)?;
    if tree.use_tree_list().is_some() || tree.star_token().is_some() {
        return None;
    }
    let name = tree.path()?.segment()?.name_ref()?;
    let on_name = name.syntax().text_range().contains_inclusive(pos.offset);
    let on_alias = tree
        .rename()
        .and_then(|r| r.name())
        .is_some_and(|n| n.syntax().text_range().contains_inclusive(pos.offset));
    (on_name || on_alias).then_some(tree)
}

fn namespaces<'db>(
    sema: &Semantics<'db, RootDatabase>,
    tree: &ast::UseTree,
) -> Option<Vec<Definition<'db>>> {
    let ns = sema.resolve_path_per_ns(&tree.path()?)?;
    let mut defs = Vec::new();
    for res in [ns.type_ns, ns.value_ns, ns.macro_ns].into_iter().flatten() {
        let def = Definition::from(res);
        // A tuple struct's constructor is also in the value namespace.
        if !defs.contains(&def) {
            defs.push(def);
        }
    }
    Some(defs)
}

// An ordinary type or expression use stays with its own namespace.
pub(super) fn additional(
    sema: &Semantics<'_, RootDatabase>,
    pos: FilePosition,
    known: impl Fn(&NavigationTarget) -> bool,
) -> Vec<NavigationTarget> {
    let Some(defs) = leaf(sema, pos).and_then(|tree| namespaces(sema, &tree)) else {
        return Vec::new();
    };
    if defs.len() < 2 {
        return Vec::new();
    }
    let mut targets = Vec::new();
    let mut confirmed = false;
    for item in defs {
        let Some(nav) = item.try_to_nav(sema).map(|t| t.call_site) else {
            continue;
        };
        if known(&nav) {
            confirmed = true;
        } else if !targets.iter().any(|other| same(other, &nav)) {
            targets.push(nav);
        }
    }
    // Never introduce alternatives without an original resolved binding.
    if confirmed { targets } else { Vec::new() }
}

pub(super) fn same(a: &NavigationTarget, b: &NavigationTarget) -> bool {
    a.file_id == b.file_id && a.focus_or_full_range() == b.focus_or_full_range()
}

fn declaration<'db>(
    sema: &Semantics<'db, RootDatabase>,
    target: &NavigationTarget,
) -> Option<Definition<'db>> {
    let range = target.focus_range?;
    let source = sema.parse_guess_edition(target.file_id);
    let name = algo::find_node_at_offset::<ast::Name>(source.syntax(), range.start())?;
    if name.syntax().text_range() != range {
        return None;
    }
    match NameClass::classify(sema, &name)? {
        NameClass::Definition(def) => Some(def),
        _ => None,
    }
}

// One use can contribute to multiple symbols. Searches for a different
// symbol may supply another import to inspect, never an ordinary reference.
fn search<'db>(
    sema: &Semantics<'db, RootDatabase>,
    def: Definition<'db>,
    rename: Option<&ast::Rename>,
    imports: &mut Vec<Site>,
    mut refs: Option<&mut Vec<Site>>,
) {
    let hits = def
        .usages(sema)
        .with_rename(rename)
        .set_exclude_library_files(true)
        .all();
    for (file, occurrences) in hits {
        let id = file.file_id(sema.db);
        for hit in occurrences {
            if hit.category.contains(ReferenceCategory::IMPORT) {
                imports.push((id, hit.range));
            }
            if let Some(points) = refs.as_mut() {
                points.push((id, hit.range));
            }
        }
    }
}

// The default reference search classifies a use in one namespace. Imports
// of a type may also bring a value with that name into scope.
fn sibling_imports<'db>(
    sema: &Semantics<'db, RootDatabase>,
    def: Definition<'db>,
    imports: &mut Vec<Site>,
) {
    let (Some(module), Some(name)) = (def.module(sema.db), def.name(sema.db)) else {
        return;
    };
    for (spelling, item) in module.scope(sema.db, Some(module)) {
        let ScopeDef::ModuleDef(item) = item else {
            continue;
        };
        let other = Definition::from(item);
        if name == spelling && def != other {
            search(sema, other, None, imports, None);
        }
    }
}

pub(super) fn extend(
    sema: &Semantics<'_, RootDatabase>,
    result: &ReferenceSearchResult,
    refs: &mut Vec<Site>,
) {
    let Some(target) = result.declaration.as_ref().map(|d| &d.nav) else {
        return;
    };
    let mut imports = Vec::new();
    for (&id, hits) in &result.references {
        for &(range, category) in hits {
            if category.contains(ReferenceCategory::IMPORT) {
                imports.push((id, range));
            }
        }
    }
    let may_share_name = matches!(
        target.kind,
        Some(SymbolKind::Function | SymbolKind::Const | SymbolKind::Static | SymbolKind::Macro)
    );
    if imports.is_empty() && !may_share_name {
        return;
    }
    let Some(def) = declaration(sema, target) else {
        return;
    };
    if may_share_name {
        sibling_imports(sema, def, &mut imports);
    }
    let mut searched = HashSet::new();
    while let Some((id, range)) = imports.pop() {
        let pos = FilePosition {
            file_id: id,
            offset: range.start(),
        };
        let Some(tree) = leaf(sema, pos) else {
            continue;
        };
        let Some(owners) = namespaces(sema, &tree) else {
            continue;
        };
        if !owners.contains(&def) {
            continue;
        }
        refs.push((id, range));
        let Some(rename) = tree.rename() else {
            continue;
        };
        let Some(binding) = rename.name() else {
            continue;
        };
        refs.push((id, binding.syntax().text_range()));
        // A re-export can change the spelling more than once. Follow
        // each (definition, name) pair once, even across cycles.
        let name = binding.syntax().text().to_string();
        for owner in owners {
            if searched.insert((owner, name.clone())) {
                let matches = (owner == def).then_some(&mut *refs);
                search(sema, owner, Some(&rename), &mut imports, matches);
            }
        }
    }
}
