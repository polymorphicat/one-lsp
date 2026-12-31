package syntax

/*
#include <stddef.h>
extern void ts_set_allocator(void *(*)(size_t), void *(*)(size_t, size_t),
                             void *(*)(void *, size_t), void (*)(void *));
static void use_default_allocator(void) {
    ts_set_allocator(NULL, NULL, NULL, NULL);
}
*/
import "C"

// go-tree-sitter installs callbacks into Go even when they just forward
// to libc. Restore Tree-sitter's native defaults once, after the binding's
// init and before any parser starts. All grammars use the same allocator.
func init() {
	C.use_default_allocator()
}
