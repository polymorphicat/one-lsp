//! Evaluate a deliberately small, total subset of Rust proc-macro source.
//! Only literal streams, identity and quote templates with direct bindings
//! are accepted. Unknown statements invalidate the whole expansion. No native
//! macro library, environment, file API or build script is ever executed.
use proc_macro2::{Group, TokenStream, TokenTree};
use ra_ap_base_db::{Env, SourceDatabase};
use ra_ap_hir_expand::{
    proc_macro::{ProcMacro, ProcMacroExpander, ProcMacroExpansionError, ProcMacroKind},
    tt::TopSubtree,
};
use ra_ap_ide::Edition;
use ra_ap_intern::Symbol;
use ra_ap_span::Span;
use ra_ap_syntax_bridge::parse_to_token_tree_static_span;
use std::{collections::BTreeMap, sync::Arc};
use syn::{Expr, FnArg, Item, Pat, Stmt};

#[derive(Debug, Clone, PartialEq, Eq)]
enum Binding {
    Input,
    Attr,
    Derive,
    Ident,
    Literal(String),
    Template(String),
}
#[derive(Debug, PartialEq, Eq)]
struct Template {
    vars: BTreeMap<String, Binding>,
    output: Binding,
}

fn binding(expr: &Expr, vars: &BTreeMap<String, Binding>) -> Option<Binding> {
    match expr {
        Expr::Path(p) => vars.get(&p.path.get_ident()?.to_string()).cloned(),
        Expr::Reference(r) => binding(&r.expr, vars),
        Expr::Field(f)
            if matches!(&f.member,syn::Member::Named(id) if id=="ident")
                && binding(&f.base, vars)? == Binding::Derive =>
        {
            Some(Binding::Ident)
        }
        Expr::Macro(m) => {
            let last = &m.mac.path.segments.last()?.ident;
            if last == "quote" {
                return Some(Binding::Template(m.mac.tokens.to_string()));
            }
            if last == "parse_macro_input" {
                let a = syn::parse2::<syn::ExprCast>(m.mac.tokens.clone()).ok()?;
                if binding(&a.expr, vars)? != Binding::Input {
                    return None;
                }
                if let syn::Type::Path(ty) = *a.ty {
                    let id = &ty.path.segments.last()?.ident;
                    if id == "DeriveInput" {
                        return Some(Binding::Derive);
                    }
                    if id == "Ident" {
                        return Some(Binding::Ident);
                    }
                }
            }
            None
        }
        Expr::MethodCall(c) if c.args.is_empty() && c.method == "into" => {
            binding(&c.receiver, vars)
        }
        Expr::MethodCall(c) if c.args.is_empty() && c.method == "unwrap" => {
            let Expr::MethodCall(parse) = c.receiver.as_ref() else {
                return None;
            };
            if parse.method != "parse" || !parse.args.is_empty() {
                return None;
            }
            let Expr::Lit(l) = parse.receiver.as_ref() else {
                return None;
            };
            let syn::Lit::Str(s) = &l.lit else {
                return None;
            };
            Some(Binding::Literal(s.value()))
        }
        Expr::Call(c) if c.args.len() == 1 => {
            let Expr::Path(path) = c.func.as_ref() else {
                return None;
            };
            if path.path.segments.last()?.ident != "from" {
                return None;
            }
            binding(c.args.first()?, vars)
        }
        _ => None,
    }
}

fn definition(f: syn::ItemFn) -> Option<ProcMacro> {
    let mut name = f.sig.ident.to_string();
    let mut kind = None;
    for attr in &f.attrs {
        if attr.path().is_ident("proc_macro_derive") {
            let args = attr
                .parse_args_with(
                    syn::punctuated::Punctuated::<syn::Meta, syn::Token![,]>::parse_terminated,
                )
                .ok()?;
            name = args.first()?.path().get_ident()?.to_string();
            kind = Some(ProcMacroKind::CustomDerive)
        } else if attr.path().is_ident("proc_macro_attribute") {
            kind = Some(ProcMacroKind::Attr)
        } else if attr.path().is_ident("proc_macro") {
            kind = Some(ProcMacroKind::Bang)
        } else if !attr.path().is_ident("doc") {
            return None;
        }
    }
    let kind = kind?;
    let mut vars = BTreeMap::new();
    for (i, arg) in f.sig.inputs.iter().enumerate() {
        let FnArg::Typed(a) = arg else { return None };
        let val = if i == 0 && kind == ProcMacroKind::Attr {
            Binding::Attr
        } else {
            Binding::Input
        };
        if let Pat::Ident(id) = a.pat.as_ref() {
            vars.insert(id.ident.to_string(), val);
        }
    }
    let (tail, stmts) = f.block.stmts.split_last()?;
    for stmt in stmts {
        let Stmt::Local(l) = stmt else { return None };
        let Pat::Ident(id) = &l.pat else { return None };
        if id.mutability.is_some() || !l.attrs.is_empty() {
            return None;
        }
        let value = binding(&l.init.as_ref()?.expr, &vars)?;
        if vars.insert(id.ident.to_string(), value).is_some() {
            return None;
        }
    }
    let output = match tail {
        Stmt::Expr(Expr::Return(r), _) => binding(r.expr.as_ref()?, &vars)?,
        Stmt::Expr(expr, None) => binding(expr, &vars)?,
        _ => return None,
    };
    Some(ProcMacro {
        name: Symbol::intern(&name),
        kind,
        expander: Arc::new(Template { vars, output }),
        disabled: false,
    })
}

pub(crate) fn extract(source: &str) -> Vec<ProcMacro> {
    if source.len() > 256 * 1024 {
        return Vec::new();
    }
    let Ok(parsed) = syn::parse_file(source) else {
        return Vec::new();
    };
    parsed
        .items
        .into_iter()
        .filter_map(|item| match item {
            Item::Fn(f) => definition(f),
            _ => None,
        })
        .take(128)
        .collect()
}

impl Template {
    fn render(&self, input: &str, attrs: &str) -> Option<String> {
        let id = || {
            if self.vars.values().any(|v| *v == Binding::Derive) {
                Some(
                    syn::parse_str::<syn::DeriveInput>(input)
                        .ok()?
                        .ident
                        .to_string(),
                )
            } else {
                Some(syn::parse_str::<syn::Ident>(input).ok()?.to_string())
            }
        };
        let lookup = |name: &str| -> Option<TokenStream> {
            match self.vars.get(name)? {
                Binding::Input | Binding::Derive => input.parse().ok(),
                Binding::Attr => attrs.parse().ok(),
                Binding::Ident => id()?.parse().ok(),
                _ => None,
            }
        };
        fn render_group(
            stream: TokenStream,
            lookup: &impl Fn(&str) -> Option<TokenStream>,
            depth: usize,
            budget: &mut usize,
        ) -> Option<TokenStream> {
            if depth > 64 {
                return None;
            }
            let mut result = TokenStream::new();
            let mut tokens = stream.into_iter();
            while let Some(token) = tokens.next() {
                match token {
                    TokenTree::Punct(p) if p.as_char() == '#' => {
                        let TokenTree::Ident(name) = tokens.next()? else {
                            return None;
                        };
                        let repl = lookup(&name.to_string())?;
                        *budget = budget.checked_sub(repl.to_string().len())?;
                        result.extend(repl)
                    }
                    TokenTree::Group(g) => result.extend([TokenTree::Group(Group::new(
                        g.delimiter(),
                        render_group(g.stream(), lookup, depth + 1, budget)?,
                    ))]),
                    t => result.extend([t]),
                }
            }
            Some(result)
        }
        match &self.output {
            Binding::Input => Some(input.to_owned()),
            Binding::Attr => Some(attrs.to_owned()),
            Binding::Literal(s) => Some(s.clone()),
            Binding::Template(s) => {
                Some(render_group(s.parse().ok()?, &lookup, 0, &mut (256 * 1024))?.to_string())
            }
            _ => None,
        }
    }
}
impl ProcMacroExpander for Template {
    fn expand(
        &self,
        _: &dyn SourceDatabase,
        subtree: &TopSubtree,
        attrs: Option<&TopSubtree>,
        _: &Env,
        _: Span,
        call_site: Span,
        _: Span,
        _: String,
    ) -> Result<TopSubtree, ProcMacroExpansionError> {
        if self.output == Binding::Input {
            return Ok(subtree.clone());
        }
        let input = subtree.to_string();
        let attr = attrs.map(ToString::to_string).unwrap_or_default();
        (input.len() + attr.len() <= 256 * 1024)
            .then(|| self.render(&input, &attr))
            .flatten()
            .and_then(|text| parse_to_token_tree_static_span(Edition::CURRENT, call_site, &text))
            .ok_or_else(|| {
                ProcMacroExpansionError::System("unsupported procedural macro input".to_owned())
            })
    }
    fn eq_dyn(&self, other: &dyn ProcMacroExpander) -> bool {
        (other as &dyn std::any::Any).downcast_ref::<Self>() == Some(self)
    }
}
