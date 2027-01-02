package server

import (
	"bytes"
	"strconv"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/lexical"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// A matched spelling only selects files to parse. Resolve namespace aliases,
// conflicting definitions and transitive includes with the ordinary index.
func (q *loadQuery) namedReferences(path string, at protocol.Position) bool {
	q.load(path)
	name := q.syntax.LookupName(path, at)
	if name == "" {
		// Local bindings and imports may have no search spelling. Skip
		// expansion only for an indexed miss, such as a cursor in a comment.
		state := q.files[path]
		return (state == protocol.Parsed || state == protocol.Partial) && q.syntax.NoReferenceAt(path, at)
	}
	lang := lexical.Language(path)
	related := q.syntax.RelatedFiles(path)
	search := q.lastSearch
	key := "\x00" + name
	if search == nil || search.path != path || search.name != key {
		search = &callerSearch{path: path, name: key}
		if lang == "julia" {
			q.juliaCandidates(path, name)
		} else {
			q.loadFiles(q.scanCandidates(related, func(_ string, src []byte) bool {
				return bytes.Contains(src, []byte(name))
			}))
		}
	} else if search.ready {
		return true
	}
	if lang == "csharp" {
		if q.loaded != len(q.files) {
			q.namespaceSuppliers(path, q.syntax.CSharpMemberInputs(path, name))
		}
	} else {
		juliaOwners := make(map[string]bool)
		for caller := range q.files {
			if q.cancelled() {
				return true
			}
			if q.pending(caller) || !related(caller) {
				continue
			}
			if lang == "julia" && q.syntax.JuliaUsesSibling(caller, name) {
				if owner := q.syntax.JuliaOwner(caller); owner != "" && !juliaOwners[owner] {
					juliaOwners[owner] = true
					q.imports(owner)
				}
			}
			if q.syntax.UsesInclude(caller, name) {
				q.imports(caller)
			}
		}
	}
	if lang == "php" && q.loaded < len(q.files) {
		q.withPHPTypes(path, func(load func(string)) {
			for caller := range q.files {
				if q.cancelled() {
					return
				}
				if !q.pending(caller) && related(caller) {
					q.syntax.PHPMethodInputs(caller, name, load)
				}
			}
		})
	}
	q.rememberSearch(search)
	return true
}

func (q *loadQuery) pythonReferences(path string, at protocol.Position) bool {
	q.load(path)
	if q.syntax.PythonFunctionLocal(path, at) {
		return true
	}
	def := q.syntax.FollowImport(path, at, q.load)
	target := filePath(def.URI)
	if target == "" {
		return false
	}
	name := q.syntax.LookupName(target, def.Range.Start)
	if name == "" || def.Range == (protocol.Range{}) {
		return false // A module itself has no single required spelling.
	}
	key := "\x00" + name
	if last := q.lastSearch; last != nil && last.ready && last.path == target && last.name == key {
		return true
	}
	related := q.syntax.RelatedFiles(path)
	seen := make(map[string]bool)
	queue := []string{name}
	for len(queue) != 0 {
		name, queue = queue[0], queue[1:]
		if seen[name] {
			continue
		}
		// Bound rescans for generated re-export chains and cycles. Exhaustive
		// loading is cheaper and preserves all aliases in this case.
		if len(seen) >= 4 {
			return false
		}
		seen[name] = true
		q.callerCandidates(symbolScan{scope: target, word: name}, related, containsIdentifier)
		for caller := range q.files {
			if q.cancelled() {
				return true
			}
			if !q.pending(caller) && related(caller) {
				queue = append(queue, q.syntax.PythonCallers(caller, name, q.load)...)
			}
		}
	}
	q.rememberSearch(&callerSearch{path: target, name: key})
	return true
}

// Select all candidate namespace signatures in one manifest pass. Running a fresh
// scan for every literal argument would repeatedly read the same cold files.
func (q *loadQuery) namespaceSuppliers(path string, names []string) {
	if len(names) == 0 || q.loaded == len(q.files) {
		return
	}
	related := q.syntax.RelatedFiles(path)
	if q.peek == nil || len(q.files) < 32 || len(names) > 32 {
		q.expand(related)
		return
	}
	q.loadFiles(q.scanCandidates(related, func(_ string, data []byte) bool {
		for _, name := range names {
			if bytes.Contains(data, []byte(name)) {
				return true
			}
		}
		return false
	}))
}

// A completion prefix changes with each keystroke. Reuse the receiver's
// candidate set until a file is added, removed or invalidated.
func (q *loadQuery) completeNamespace(path, text string, at protocol.Position) []protocol.Completion {
	if q == nil || !lexical.NeedsNamespace(path) || q.loaded == len(q.files) {
		return nil
	}
	if lexical.Language(path) == "php" {
		return q.phpCompletion(path, text, at)
	}
	owner := q.syntax.CompletionOwner(path, text, at)
	if owner == "" {
		return nil
	}
	key := "\x00receiver:" + owner
	csharp := lexical.Language(path) == "csharp"
	if csharp {
		// Different call chains can start at the same receiver. Reuse the
		// selected files only for the same dot across prefix changes.
		prefix, end, _ := protocol.CompletionPrefix(text, at)
		key += ":" + strconv.Itoa(end-len(prefix))
	}
	if last := q.lastSearch; last == nil || last.path != path || last.name != key {
		q.namespaceSuppliers(path, []string{owner[strings.LastIndexByte(owner, '.')+1:]})
	} else if last.ready {
		return nil
	}
	if csharp {
		// Each step can introduce one new receiver declaration. Stop at
		// the first unresolved step or repeated type.
		for range 8 {
			next := q.syntax.CSharpCompletionResult(path, text, at)
			if next == "" || next == owner || q.cancelled() {
				break
			}
			owner = next
			q.namespaceSuppliers(path, []string{owner[strings.LastIndexByte(owner, '.')+1:]})
		}
	}
	q.namespaceSuppliers(path, q.syntax.CompletionBases(path, owner))
	q.rememberSearch(&callerSearch{path: path, name: key})
	return nil
}
