//go:build !unix

package credentials

import "io/fs"

// Ownership isn't exposed portably outside Unix; rely on the symlink and
// permission checks there.
func ownedByCurrentUser(fs.FileInfo) bool { return true }
