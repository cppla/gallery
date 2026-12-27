//go:build !linux && !darwin

package gallery

import "io/fs"

// Platforms without a reliable file identity/change marker retain preview
// generation but disable persistent media caches and HTTP validators.
func mediaFileVersion(_ fs.FileInfo) (string, bool)       { return "", false }
func uploadedFileIdentity(_ string, _ fs.FileInfo) string { return "" }
