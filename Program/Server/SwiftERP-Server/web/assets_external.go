//go:build !embed

package web

import "io/fs"

func Embedded() fs.FS { return nil }
