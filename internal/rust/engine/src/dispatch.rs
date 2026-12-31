//! Validate method dispatch and trait calls with an unconstrained destination type.
use ra_ap_hir::{AsAssocItem, AssocItem, AssocItemContainer, GenericDef, Semantics};
use ra_ap_ide::{FilePosition, FileRange, NavigationTarget, RootDatabase};
use ra_ap_syntax::{
    AstNode, algo,
    ast::{self, HasName},
};

pub(super) fn method_at(
    sema: &Semantics<'_, RootDatabase>,
    target: &NavigationTarget,
) -> Option<AssocItem> {
    let range = target.focus_range?;
    let source = sema.parse_guess_edition(target.file_id);
    let func = algo::find_node_at_offset::<ast::Fn>(source.syntax(), range.start())?;
    if func.name()?.syntax().text_range() != range {
        return None;
    }
    sema.to_def(&func)?.as_assoc_item(sema.db)
}

// A blanket impl can match the receiver even though its destination type
// remains unknown. In that case only the trait declaration is established.
pub(super) fn blanket_trait_method(
    sema: &Semantics<'_, RootDatabase>,
    target: &NavigationTarget,
) -> Option<FileRange> {
    let db = sema.db;
    let item = method_at(sema, target)?;
    let AssocItemContainer::Impl(implementation) = item.container(db) else {
        return None;
    };
    let reference = implementation.trait_ref(db)?;
    let tr = reference.trait_();
    let receiver = reference.self_ty().as_type_param(db)?;
    let destination = item.as_function()?.ret_type(db).as_type_param(db)?;
    // The return parameter must participate in trait selection itself.
    // A generic method on a known impl does not need this fallback.
    let args = GenericDef::Trait(tr).params(db);
    if destination == receiver
        || !(1..args.len()).any(|index| {
            reference
                .get_type_argument(index)
                .and_then(|ty| ty.as_type_param(db))
                == Some(destination)
        })
    {
        return None;
    }
    let name = item.name(db)?;
    let method = tr.items(db).into_iter().find_map(|m| {
        let f = m.as_function()?;
        (m.name(db)? == name).then_some(f)
    })?;
    let token = sema.source(method)?.value.name()?;
    let site = sema.original_range(token.syntax());
    Some(FileRange {
        file_id: site.file_id.file_id(db),
        range: site.range,
    })
}

// rust-analyzer can suggest a same-named field when a method is unavailable.
// Rust requires parentheses to call a callable field: (value.field)().
// Preserve real field uses, including a macro input expanded in both roles.
pub(super) fn field_as_method(sema: &Semantics<'_, RootDatabase>, pos: FilePosition) -> bool {
    let source = sema.parse_guess_edition(pos.file_id);
    let mut method = false;
    for name in sema.find_namelike_at_offset_with_descend(source.syntax(), pos.offset) {
        let Some(name) = name.as_name_ref() else {
            return false;
        };
        let call = name.syntax().parent().and_then(ast::MethodCallExpr::cast);
        if call.and_then(|c| c.name_ref()).as_ref() != Some(name) {
            return false;
        }
        method = true;
    }
    method
}

#[derive(PartialEq)]
pub(super) enum Destination {
    Known,
    Unspecified,
    Missing,
}

// Distinguish an unconstrained result from a lost destination. If a field
// or an explicit type was removed, jumping to a generic SDK declaration
// would conceal the broken link. Use the live syntax and types only.
pub(super) fn destination(sema: &Semantics<'_, RootDatabase>, pos: FilePosition) -> Destination {
    let source = sema.parse_guess_edition(pos.file_id);
    let Some(call) = algo::find_node_at_offset::<ast::MethodCallExpr>(source.syntax(), pos.offset)
    else {
        return Destination::Known;
    };
    if !call
        .name_ref()
        .is_some_and(|name| name.syntax().text_range().contains_inclusive(pos.offset))
    {
        return Destination::Known;
    }
    let parent = call.syntax().parent();
    if !sema
        .type_of_expr(&ast::Expr::MethodCallExpr(call))
        .is_some_and(|info| info.original.is_unknown() && info.adjusted().is_unknown())
    {
        return Destination::Known;
    }
    if let Some(field) = parent.clone().and_then(ast::RecordExprField::cast)
        && sema
            .resolve_record_field(&field)
            .is_none_or(|(_, _, ty)| ty.is_unknown())
    {
        return Destination::Missing;
    }
    if let Some(stmt) = parent.and_then(ast::LetStmt::cast)
        && let Some(ty @ ast::Type::PathType(_)) = stmt.ty()
        && sema.resolve_type(&ty).is_none_or(|ty| ty.is_unknown())
    {
        return Destination::Missing;
    }
    Destination::Unspecified
}
