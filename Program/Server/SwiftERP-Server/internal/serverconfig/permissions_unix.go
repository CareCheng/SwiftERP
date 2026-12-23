//go:build !windows

package serverconfig

import "os"

func privateMode(mode os.FileMode) bool { return mode.Perm()&0077 == 0 }

func MakePrivate(path string, directory bool) error {
	mode := os.FileMode(0600)
	if directory {
		mode = 0700
	}
	return os.Chmod(path, mode)
}
