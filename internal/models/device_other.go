//go:build !unix

package models

// device is unknown on systems without Unix file stats, which callers treat as "maybe".
func device(string) (uint64, bool) { return 0, false }
