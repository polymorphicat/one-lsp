//! Convert embedded analysis results into single-range, plain-text LSP edits.
use crate::line_span;
use line_index::LineIndex;
use ra_ap_ide::{
    Analysis, CompletionConfig, CompletionFieldsToResolve, CompletionItemKind, DiagnosticsConfig,
    FilePosition, RaFixtureConfig, SymbolKind,
};
use ra_ap_syntax::{AstNode, algo, ast};
use serde_json::{Value, json};
use std::cmp::Reverse;

const LIMIT: usize = 200;

// Only offer an inserted .await where the nearest enclosing function,
// closure or async block permits it. A synchronous closure resets the scope.
fn async_context(analysis: &Analysis, pos: FilePosition) -> bool {
    let Ok(file) = analysis.parse(pos.file_id) else {
        return false;
    };
    for node in algo::ancestors_at_offset(file.syntax(), pos.offset) {
        if let Some(f) = ast::Fn::cast(node.clone()) {
            return f.async_token().is_some();
        }
        if let Some(c) = ast::ClosureExpr::cast(node.clone()) {
            return c.async_token().is_some();
        }
        if let Some(b) = ast::BlockExpr::cast(node.clone()) {
            if b.async_token().is_some() {
                return true;
            }
            if b.const_token().is_some() {
                return false;
            }
        }
        if ast::Const::can_cast(node.kind()) || ast::Static::can_cast(node.kind()) {
            return false;
        }
    }
    false
}

// rust-analyzer scores type and scope relevance independently of the
// characters already present. Keep fuzzy matches available to the client.
fn match_rank(prefix: &str, lookup: &str) -> u8 {
    let prefix = prefix.strip_prefix("r#").unwrap_or(prefix);
    let lookup = lookup.strip_prefix("r#").unwrap_or(lookup);
    if lookup == prefix {
        return 0;
    }
    if lookup.starts_with(prefix) {
        return 1;
    }
    if lookup
        .as_bytes()
        .get(..prefix.len())
        .is_some_and(|s| s.eq_ignore_ascii_case(prefix.as_bytes()))
    {
        return 2;
    }
    let mut rest = lookup.chars();
    if prefix
        .chars()
        .all(|c| rest.any(|l| c.eq_ignore_ascii_case(&l)))
    {
        3
    } else {
        4
    }
}

// LSP CompletionItemKind is a different enum from rust-analyzer's.
fn lsp_kind(kind: CompletionItemKind) -> u8 {
    use CompletionItemKind::{Binding, BuiltinType, InferredType, Keyword, SymbolKind as Symbol};
    use SymbolKind::*;
    match kind {
        Symbol(Method) => 2,
        Symbol(Function | Macro | ProcMacro) => 3,
        Symbol(Field) => 5,
        Binding | Symbol(Local | SelfParam | ValueParam | Static) => 6,
        BuiltinType | InferredType | Symbol(SelfType | TypeAlias) => 7,
        Symbol(Trait) => 8,
        Symbol(CrateRoot | Module | ToolModule) => 9,
        Symbol(Enum) => 13,
        Keyword => 14,
        Symbol(Variant) => 20,
        Symbol(Const | ConstParam) => 21,
        Symbol(Struct | Union) => 22,
        Symbol(TypeParam | LifetimeParam) => 25,
        _ => 1,
    }
}

pub(super) fn complete(analysis: &Analysis, pos: FilePosition, lines: &LineIndex) -> Option<Value> {
    let cfg = CompletionConfig {
        enable_postfix_completions: false,
        enable_imports_on_the_fly: false,
        enable_self_on_the_fly: true,
        enable_auto_iter: true,
        enable_auto_await: async_context(analysis, pos),
        enable_auto_dyn: false,
        enable_private_editable: false,
        enable_term_search: false,
        enable_turbofish: false,
        term_search_fuel: 0,
        full_function_signatures: true,
        callable: None,
        add_colons_to_module: false,
        add_semicolon_to_unit: false,
        snippet_cap: None,
        insert_use: DiagnosticsConfig::test_sample().insert_use,
        prefer_no_std: false,
        prefer_prelude: true,
        prefer_absolute: false,
        snippets: vec![],
        limit: None,
        fields_to_resolve: CompletionFieldsToResolve::empty(),
        exclude_flyimport: vec![],
        exclude_traits: &[],
        ra_fixture: RaFixtureConfig::default(),
    };
    let text = analysis.file_text(pos.file_id).ok()?;
    let items = analysis
        .completions(&cfg, pos, None)
        .ok()?
        .unwrap_or_default();
    let mut ranked = Vec::with_capacity(items.len());
    for item in &items {
        // Never insert an implicit use, a snippet or a second edit.
        if item.is_snippet || item.text_edit.len() != 1 || !item.import_to_add.is_empty() {
            continue;
        }
        let edit = item.text_edit.iter().next()?;
        if !edit.delete.contains_inclusive(pos.offset)
            || !item.source_range.contains_inclusive(pos.offset)
        {
            continue;
        }
        let Some(prefix) =
            text.get(usize::from(item.source_range.start())..usize::from(pos.offset))
        else {
            continue;
        };
        let key = (
            match_rank(prefix, item.lookup()),
            Reverse(item.relevance.score()),
            item.lookup(),
            &item.label,
        );
        ranked.push((key, item, edit));
    }
    // Apply the cap *after* matching so a typed name can surface in a large
    // impl. Let the client request a fresh list when the prefix changes.
    let incomplete = ranked.len() > LIMIT;
    if incomplete {
        ranked.select_nth_unstable_by_key(LIMIT, |x| x.0);
        ranked.truncate(LIMIT);
    }
    ranked.sort_unstable_by_key(|x| x.0);
    let mut out = Vec::with_capacity(ranked.len());
    for (_, item, edit) in ranked {
        let range = line_span(lines, edit.delete)?;
        out.push(json!({
            "label":item.label.primary.as_str(), "kind":lsp_kind(item.kind),
            "detail":item.detail.as_deref().unwrap_or_default(),
            "filterText":item.lookup(), "sortText":format!("{:03}", out.len()),
            "textEdit":{"range":range, "newText":edit.insert.as_str()}
        }));
    }
    Some(if incomplete {
        json!({"isIncomplete": true, "items":out})
    } else {
        Value::Array(out)
    })
}
