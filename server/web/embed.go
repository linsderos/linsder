package web

import (
	"embed"
	"io/fs"
)

//go:embed all:static
var StaticFS embed.FS

// SubFS returns the embedded static directory rooted at static/.
func SubFS() fs.FS {
	sub, err := fs.Sub(StaticFS, "static")
	if err != nil {
		panic(err)
	}
	return sub
}
