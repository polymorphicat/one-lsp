//! Follow explicit function imports which introduce another spelling.
//! The normal reference search uses the declared name. Each additional
//! search still matches the definition in HIR, including through re-exports.
use ra_ap_hir::Semantics;
use ra_ap_ide::{FileId, RootDatabase, TextRange};
use ra_ap_ide_db::{
    defs::{Definition, NameRefClass},
    search::ReferenceCategory,
};
use ra_ap_syntax::{
    AstNode, algo,
    ast::{self, HasName},
};
use std::collections::HashSet;

type Site = (FileId, TextRange);

fn alias<'db>(
    sema: &Semantics<'db, RootDatabase>,
    (id, range): Site,
) -> Option<(Definition<'db>, ast::Rename, ast::Name)> {
    let file = sema.parse_guess_edition(id);
    let name = algo::find_node_at_offset::<ast::NameRef>(file.syntax(), range.start())?;
    let tree = name.syntax().ancestors().find_map(ast::UseTree::cast)?;
    let rename = tree.rename()?;
    if name.syntax().text_range() != range || tree.path()?.segment()?.name_ref()? != name {
        return None;
    }
    let NameRefClass::Definition(def @ Definition::Function(_), _) =
        NameRefClass::classify(sema, &name)?
    else {
        return None;
    };
    let binding = rename.name()?;
    Some((def, rename, binding))
}

pub(super) fn extend(
    sema: &Semantics<'_, RootDatabase>,
    mut imports: Vec<Site>,
    refs: &mut Vec<Site>,
) {
    let mut searched = HashSet::new();
    while let Some(site) = imports.pop() {
        let Some((def, rename, binding)) = alias(sema, site) else {
            continue;
        };
        // Each binding is a distinct source site. Repeated spellings and
        // re-export cycles require just one search per underlying function.
        refs.push((site.0, binding.syntax().text_range()));
        if !searched.insert((def, binding.syntax().text().to_string())) {
            continue;
        }
        let hits = def
            .usages(sema)
            .with_rename(Some(&rename))
            .set_exclude_library_files(true)
            .all();
        for (file, occurrences) in hits {
            let id = file.file_id(sema.db);
            for hit in occurrences {
                refs.push((id, hit.range));
                if hit.category.contains(ReferenceCategory::IMPORT) {
                    imports.push((id, hit.range));
                }
            }
        }
    }
}
