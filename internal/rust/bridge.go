//go:build rust_analyzer

package rust

/*
#cgo LDFLAGS: -lone_lsp_rust
#cgo linux LDFLAGS: -ldl -lpthread -lm
#cgo darwin LDFLAGS: -framework Security -framework CoreFoundation -liconv
#include <stddef.h>
#ifdef __linux__
#include <features.h>
#ifdef __GLIBC__
#include <malloc.h>
#define ONE_TRIM 1
#endif
#endif
#ifndef ONE_TRIM
#define ONE_TRIM 0
#endif
// glibc can retain separate arenas for different Go worker threads.
// Trim after a whole database has been released, never on an edit.
static void releaseRustPages(void) {
#ifdef __GLIBC__
    malloc_trim(0);
#endif
}
typedef struct OneRA OneRA;
int one_ra_target(const unsigned char *, size_t);
OneRA *one_ra_new(const unsigned char *, size_t);
char *one_ra_query(OneRA *, const unsigned char *, size_t);
void one_ra_free_text(char *);
void one_ra_drop(OneRA *);
size_t one_ra_live_bytes(void);
*/
import "C"

import (
	"sync"
	"time"
)

const Available = true

func matchTarget(selector string) (enabled, valid bool) {
	if len(selector) == 0 || len(selector) > 4096 {
		return false, false
	}
	data := []byte(selector)
	result := C.one_ra_target((*C.uchar)(&data[0]), C.size_t(len(data)))
	return result == 1, result >= 0
}

// Set by the native build to invalidate the Go link cache after Rust edits.
var archiveID string

type database struct{ ptr *C.OneRA }

func create(data []byte) database {
	return database{C.one_ra_new((*C.uchar)(&data[0]), C.size_t(len(data)))}
}
func (d database) active() bool { return d.ptr != nil }
func (d database) query(data []byte) []byte {
	out := C.one_ra_query(d.ptr, (*C.uchar)(&data[0]), C.size_t(len(data)))
	if out == nil {
		return nil
	}
	defer C.one_ra_free_text(out)
	return []byte(C.GoString(out))
}

// rust-analyzer drops some objects on worker threads after the host
// goes away. Coalesce large disposals and trim once that work has settled.
var trim struct {
	sync.Mutex
	timer *time.Timer
}

func (d database) close() {
	if d.active() {
		C.one_ra_drop(d.ptr)
		if C.ONE_TRIM != 0 {
			trim.Lock()
			if trim.timer == nil {
				trim.timer = time.AfterFunc(600*time.Millisecond, func() { C.releaseRustPages() })
			} else {
				trim.timer.Reset(600 * time.Millisecond)
			}
			trim.Unlock()
		}
	}
}

func LiveBytes() uint64 { return uint64(C.one_ra_live_bytes()) }
