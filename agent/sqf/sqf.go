// Package sqf holds the script half of the server add-on: the files that are
// packed into ideal_agent.pbo. They are data to Go and are only carried here.
package sqf

import (
	"embed"
	"io/fs"
)

// The files sit one folder down because the Go toolchain takes a config.cpp
// beside Go files for C++ source of the package.
//
//go:embed addon
var addon embed.FS

// Files is the add-on's content, with paths as they are inside the PBO
// (config.cpp, functions/fn_….sqf).
var Files = mustSub(addon, "addon")

func mustSub(fsys fs.FS, dir string) fs.FS {
	sub, err := fs.Sub(fsys, dir)
	if err != nil {
		panic(err)
	}
	return sub
}
