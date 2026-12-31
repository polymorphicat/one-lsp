//go:build rustc_driver && rust_analyzer

package rust

/*
#cgo LDFLAGS: -lone_lsp_borrow
#include <stddef.h>
// V2 adds an independent cfg section after Cargo features.
char *one_borrow_check_v2(const unsigned char*, size_t);
void one_borrow_drop(char*);
*/
import "C"

const compilerEnabled = true

func runCompiler(b []byte) []byte {
	out := C.one_borrow_check_v2((*C.uchar)(&b[0]), C.size_t(len(b)))
	if out == nil {
		return nil
	}
	defer C.one_borrow_drop(out)
	return []byte(C.GoString(out))
}
