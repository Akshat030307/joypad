//go:build !unix

package models

import "os"

// device cannot tell filesystems apart without Unix file stats, so every folder
// that can be read counts as the same one. The walk does not follow links or
// junctions, so it still stays within each search root.
func device(p string) (uint64, bool) {
	_, err := os.Stat(p)
	return 0, err == nil
}
