// Package seams lets a test run dnstm against a temporary directory instead
// of the server it runs on. Nothing else uses it: without SetRoot, every path
// keeps its value.
//
// The hooks for everything else, such as commands, users and downloads, are in
// the seams.go of the packages they belong to.
package seams

import "path/filepath"

var apply []func(root string)

// Paths registers absolute paths for SetRoot. Call it from init, when they
// have their real values.
func Paths(paths ...*string) {
	for _, p := range paths {
		real := *p
		OnRoot(func(root string) { *p = filepath.Join(root, real) })
	}
}

// OnRoot registers what else has to change with the root.
func OnRoot(f func(root string)) { apply = append(apply, f) }

// SetRoot moves every registered path under root; "/" restores them.
func SetRoot(root string) {
	for _, f := range apply {
		f(root)
	}
}
