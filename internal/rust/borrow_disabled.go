//go:build !rustc_driver || !rust_analyzer

package rust

const compilerEnabled = false

func runCompiler([]byte) []byte { return nil }
