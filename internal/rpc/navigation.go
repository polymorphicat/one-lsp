package rpc

import (
	"slices"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func (g *Graph) At(uri string, p protocol.Position) *Link {
	report := g.Report()
	for i := range report.Links {
		l := &report.Links[i]
		if l.URI == uri && (l.Range.Contains(p) || l.Site.Contains(p)) {
			return l
		}
	}
	return nil
}

// Only inline comments have a separate marker. Ordinary F12 on a call
// always stays with the client, even if its CodeLens is placed on the call.
func (l *Link) Marker(at protocol.Position) bool {
	return l.Source != "external" && l.Range.Contains(at)
}

func (l *Link) Location() protocol.Location {
	return protocol.Location{URI: l.Handler.URI, Range: l.Handler.Selection}
}
func (l *Link) title() string {
	if l.Issue != "" {
		return "RPC ? " + l.Issue
	}
	return "RPC → " + l.To + " · " + l.Operation
}
func (l *Link) Hover(at protocol.Position, h *protocol.Hover) *protocol.Hover {
	text := l.title()
	if len(l.Evidence) != 0 {
		text += "\n\n" + strings.Join(l.Evidence, " → ")
	}
	if len(l.Bindings) > 0 {
		text += "\n\n" + strings.Join(l.Bindings, ", ")
	}
	if h != nil {
		text = h.Contents + "\n\n" + text
	}
	span := l.Site
	if l.Range.Contains(at) {
		span = l.Range
	}
	return &protocol.Hover{Contents: text, Range: span}
}

type command struct {
	Title     string `json:"title"`
	Command   string `json:"command"`
	Arguments []any  `json:"arguments,omitempty"`
}
type Lens struct {
	Range   protocol.Range `json:"range"`
	Command command        `json:"command"`
}

func (g *Graph) Lenses(uri string) []Lens {
	lenses := []Lens{}
	for _, l := range g.Report().Links {
		if l.URI != uri {
			continue
		}
		cmd := command{Title: l.title(), Command: "one-lsp.showRPC"}
		if l.Handler != nil {
			// Resolve the current marker on click, in case a deployment changed
			// while a lens was visible.
			cmd.Command = "one-lsp.openRPC"
			cmd.Arguments = []any{uri, l.Range.Start}
		}
		lenses = append(lenses, Lens{Range: l.Range, Command: cmd})
	}
	return lenses
}

func (g *Graph) References(uri string, at protocol.Position, include bool, refs []protocol.Location) []protocol.Location {
	marker := g.At(uri, at)
	if marker != nil && marker.Marker(at) && marker.Handler != nil {
		uri, at = marker.Handler.URI, marker.Handler.Selection.Start
		if include {
			refs = append(refs, marker.Location())
		}
	}
	for _, l := range g.Report().Links {
		if l.Handler == nil || l.Handler.URI != uri || !l.Handler.Selection.Contains(at) {
			continue
		}
		loc := protocol.Location{URI: l.URI, Range: l.Site}
		if !slices.Contains(refs, loc) {
			refs = append(refs, loc)
		}
	}
	return refs
}

func (g *Graph) Calls(item protocol.CallItem, incoming bool, out []protocol.Call) []protocol.Call {
	groups := map[protocol.CallItem]int{}
	for _, link := range g.Report().Links {
		if link.Handler == nil || link.Caller == nil {
			continue
		}
		match, target := link.Caller, link.Handler
		if incoming {
			match, target = target, match
		}
		if item.URI != match.URI || item.Selection != match.Selection || item.Name != match.Name {
			continue
		}
		other := *target
		other.Detail += " · RPC " + link.Operation
		i, ok := groups[other]
		if !ok {
			i = len(out)
			groups[other] = i
			if incoming {
				out = append(out, protocol.Call{From: &other})
			} else {
				out = append(out, protocol.Call{To: &other})
			}
		}
		out[i].Ranges = append(out[i].Ranges, link.Site)
	}
	return out
}
