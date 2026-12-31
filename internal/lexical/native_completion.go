package lexical

import (
	"context"
	"crypto/sha256"
	"github.com/polymorphicat/one-lsp/internal/protocol"
	"slices"
	"strings"
)

// NativeCompletionCache holds the most recent C or C++ receiver in a session.
// Reuse is safe across prefix changes only if the surrounding bytes, input
// order and all included files (including unsaved overlays) match.
type NativeCompletionCache struct {
	offset  int
	inputs  []nativeInput
	members []protocol.Completion
}

type nativeInput struct {
	uri string
	sum [sha256.Size]byte
}

func (c *NativeCompletionCache) matches(next *NativeCompletionCache) bool {
	return c != nil && c.offset == next.offset && slices.Equal(c.inputs, next.inputs)
}

func (c *NativeCompletionCache) filter(prefix string) []protocol.Completion {
	items := suggestions{prefix: prefix, seen: map[string]bool{}}
	for _, item := range c.members {
		items.add(item.Label, item.Detail, item.Kind)
	}
	return items.sorted()
}

func (c *NativeCompletionCache) remember(ctx context.Context, next NativeCompletionCache) {
	if c == nil || len(next.members) == 0 || len(next.members) > 256 || (ctx != nil && ctx.Err() != nil) {
		return
	}
	budget := 64 << 10
	for _, item := range next.members {
		budget -= len(item.Label) + len(item.Detail)
		if budget < 0 {
			return
		}
	}
	// A short name can be a substring of a multi-megabyte source buffer.
	for i, item := range next.members {
		next.members[i].Label = strings.Clone(item.Label)
		next.members[i].Detail = strings.Clone(item.Detail)
	}
	*c = next
}
