//go:build !windows

package install

import "io"

// FromDoubleClick does nothing on this system.
func FromDoubleClick(string, io.Reader, io.Writer) (code int, handled bool) { return 0, false }
