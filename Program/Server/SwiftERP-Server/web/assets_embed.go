//go:build embed

package web

import (
	"embed"
	"io/fs"
)

//go:embed dist
var dist embed.FS

func Embedded() fs.FS {
	bundle, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err)
	}
	return bundle
}
