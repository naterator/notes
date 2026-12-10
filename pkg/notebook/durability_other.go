//go:build windows || plan9 || js || wasip1

package notebook

import "os"

// Directory fsync is unavailable or not portable on these targets. File
// contents are still synced before create and replacement return.
func syncDirectory(*os.Root) error { return nil }
