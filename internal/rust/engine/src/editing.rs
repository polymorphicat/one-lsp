//! Editor operations which need type information from the live analysis.
use crate::{Engine, span};
use line_index::{LineIndex, WideEncoding, WideLineCol};
use ra_ap_hir::{AsAssocItem, AssocItem, ClosureStyle, Impl, Semantics};
use ra_ap_ide::{
    AdjustmentHints, AdjustmentHintsMode, Analysis, ClosureReturnTypeHints, DiscriminantHints,
    FileId, FilePosition, GenericParameterHints, GotoDefinitionConfig, ImplicitDropHints,
    InlayFieldsToResolve, InlayHintPosition, InlayHintsConfig, InlayKind, LifetimeElisionHints,
    RaFixtureConfig, RenameConfig, RootDatabase, TextRange, TextSize, TypeHintsPlacement,
};
use ra_ap_syntax::{
    AstNode, algo,
    ast::{self, HasName},
};
use serde::Deserialize;
use serde_json::{Value, json};
use std::collections::HashSet;

#[derive(Deserialize)]
pub(super) struct Position {
    line: u32,
    character: u32,
}

#[derive(Deserialize)]
pub(super) struct Range {
    start: Position,
    end: Position,
}

impl Position {
    pub(super) fn offset(&self, lines: &LineIndex) -> Option<TextSize> {
        let col = lines.to_utf8(
            WideEncoding::Utf16,
            WideLineCol {
                line: self.line,
                col: self.character,
            },
        )?;
        let line = lines.line(self.line)?;
        if col.col > u32::from(line.len()) {
            return None;
        }
        let offset = lines.offset(col)?;
        (lines.try_line_col(offset)? == col).then_some(offset)
    }
}

pub(super) fn hints(
    analysis: &Analysis,
    file: FileId,
    lines: &LineIndex,
    range: Range,
) -> Option<Value> {
    // Editors sometimes request through line_count:0 even without a final LF.
    let Some(start) = range.start.offset(lines) else {
        return Some(json!([]));
    };
    let end = range.end.offset(lines).or_else(|| {
        let eof = lines.try_line_col(lines.len())?;
        (range.end.line > eof.line && range.end.character == 0).then_some(lines.len())
    });
    let Some(end) = end.filter(|&end| end > start) else {
        return Some(json!([]));
    };
    let hints = analysis
        .inlay_hints(&hint_config(), file, Some(TextRange::new(start, end)))
        .ok()?;
    let mut out = Vec::new();
    for hint in hints {
        let offset = match hint.position {
            InlayHintPosition::Before => hint.range.start(),
            InlayHintPosition::After => hint.range.end(),
        };
        let pos = lines.to_wide(WideEncoding::Utf16, lines.try_line_col(offset)?)?;
        let kind = match hint.kind {
            InlayKind::Type | InlayKind::Chaining => 1,
            InlayKind::Parameter | InlayKind::GenericParameter => 2,
            _ => continue,
        };
        out.push(json!({
            "position": {"line": pos.line, "character": pos.col},
            "label": hint.label.to_string(), "kind":kind,
            "paddingLeft":hint.pad_left, "paddingRight":hint.pad_right,
        }));
    }
    Some(Value::Array(out))
}

fn hint_config() -> InlayHintsConfig<'static> {
    InlayHintsConfig {
        render_colons: true,
        type_hints: true,
        type_hints_placement: TypeHintsPlacement::Inline,
        parameter_hints: true,
        parameter_hints_for_missing_arguments: false,
        chaining_hints: true,
        generic_parameter_hints: GenericParameterHints {
            type_hints: false,
            lifetime_hints: false,
            const_hints: true,
        },
        max_length: Some(32),
        // The bridge emits eagerly rendered labels, not edits or links.
        fields_to_resolve: InlayFieldsToResolve {
            resolve_text_edits: true,
            resolve_label_location: true,
            resolve_hint_tooltip: true,
            resolve_label_tooltip: true,
            resolve_label_command: true,
        },
        sized_bound: false,
        discriminant_hints: DiscriminantHints::Never,
        adjustment_hints: AdjustmentHints::Never,
        adjustment_hints_disable_reborrows: false,
        adjustment_hints_mode: AdjustmentHintsMode::Prefix,
        adjustment_hints_hide_outside_unsafe: false,
        closure_return_type_hints: ClosureReturnTypeHints::Never,
        closure_capture_hints: false,
        binding_mode_hints: false,
        implicit_drop_hints: ImplicitDropHints::Never,
        implied_dyn_trait_hints: false,
        lifetime_elision_hints: LifetimeElisionHints::Never,
        param_names_for_lifetime_elision_hints: false,
        hide_inferred_type_hints: false,
        hide_named_constructor_hints: false,
        hide_closure_initialization_hints: false,
        hide_closure_parameter_hints: false,
        range_exclusive_hints: false,
        closure_style: ClosureStyle::ImplFn,
        closing_brace_hints_min_lines: None,
        ra_fixture: RaFixtureConfig::default(),
    }
}

// A trait method can be shadowed by a method on an implementor even if
// rust-analyzer returns an unannotated edit. Check unedited impl blocks too.
fn conflicts(db: &RootDatabase, method: AssocItem, new: &str) -> bool {
    let matches = |item: AssocItem| item.name(db).is_some_and(|name| name.as_str() == new);
    let in_trait = |tr: ra_ap_hir::Trait| tr.items_with_supertraits(db).into_iter().any(matches);
    let on_receiver = |ty| {
        Impl::all_for_type(db, ty).into_iter().any(|imp| {
            imp.items(db).into_iter().any(matches) || imp.trait_(db).is_some_and(in_trait)
        })
    };
    if let Some(tr) = method.container_or_implemented_trait(db) {
        return in_trait(tr)
            || Impl::all_for_trait(db, tr)
                .into_iter()
                .any(|imp| on_receiver(imp.self_ty(db)));
    }
    method.implementing_ty(db).is_none_or(on_receiver)
}

impl Engine {
    // Non-associated symbols retain the lexical renamer's alias handling
    // and before/after binding checks. Once a method is identified, an
    // unsafe edit must never fall back to an identifier-only rename.
    pub(super) fn method_rename(
        &self,
        analysis: &Analysis,
        pos: FilePosition,
        next: Option<&str>,
    ) -> Option<Value> {
        let db = self.host.raw_database();
        let sema = Semantics::new(db);
        let cfg = GotoDefinitionConfig {
            ra_fixture: RaFixtureConfig::default(),
        };
        let targets = analysis
            .goto_definition(pos, &cfg)
            .ok()?
            .map(|v| v.info)
            .unwrap_or_default();
        let mut methods = targets.iter().filter_map(|target| {
            let range = target.focus_range?;
            let source = sema.parse_guess_edition(target.file_id);
            let func = algo::find_node_at_offset::<ast::Fn>(source.syntax(), range.start())?;
            if func.name()?.syntax().text_range() != range {
                return None;
            }
            sema.to_def(&func)?.as_assoc_item(db)
        });
        let Some(method) = methods.next() else {
            return Some(Value::Null);
        };
        let reject = || Some(json!({"rejected": true}));
        if targets.len() != 1 {
            return reject();
        }
        let Ok(prepared) = analysis.prepare_rename(pos).ok()? else {
            return reject();
        };
        let text = analysis.file_text(pos.file_id).ok()?;
        let old = &text[prepared.range];
        let mut sites = Vec::new();
        if let Some(next) = next.filter(|&next| next != old) {
            if conflicts(db, method, next) {
                return Some(json!({"conflict": true}));
            }
            let Some(edits) = self.method_sites(analysis, pos, old, next) else {
                return reject();
            };
            sites = edits;
        }
        Some(json!({"old":old,"range":span(analysis,pos.file_id,prepared.range)?,"sites":sites}))
    }

    fn method_sites(
        &self,
        analysis: &Analysis,
        pos: FilePosition,
        old: &str,
        next: &str,
    ) -> Option<Vec<Value>> {
        let mut sites = Vec::new();
        // Local files can be loaded in the VFS but detached from every
        // active crate. A rename would silently skip references in them.
        let mut local = HashSet::new();
        for (path, &file) in &self.ids {
            if !path.starts_with("/src/") {
                continue;
            }
            local.insert(file);
            if analysis.file_text(file).ok()?.contains(old)
                && analysis.crates_for(file).ok()?.is_empty()
            {
                return None;
            }
        }
        let config = RenameConfig {
            prefer_no_std: false,
            prefer_prelude: true,
            prefer_absolute: false,
            show_conflicts: true,
        };
        let Ok(change) = analysis.rename(pos, next, &config).ok()? else {
            return None;
        };
        if change.is_snippet
            || !change.file_system_edits.is_empty()
            || !change.annotations.is_empty()
        {
            return None;
        }
        for (id, (edits, snippet)) in change.source_file_edits {
            if !local.contains(&id) || snippet.is_some() {
                return None;
            }
            let uri = self.uris.get(id.index() as usize)?;
            let source = analysis.file_text(id).ok()?;
            for edit in edits.iter() {
                if edit.insert != next || &source[edit.delete] != old {
                    return None;
                }
                sites.push(json!({"uri":uri,"range":span(analysis,id,edit.delete)?}));
            }
        }
        Some(sites)
    }
}
