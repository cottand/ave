//go:build !embed

package web

import "io/fs"

// FS returns nil unless built with `-tags embed`, in which case it holds the
// SvelteKit build copied into dist/.
func FS() fs.FS {
	return nil
}
