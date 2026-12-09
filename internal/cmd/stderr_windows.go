//go:build windows

package cmd

// detachStderr is a no-op, and that is a known gap: a child on Windows shares
// the parent's console, so anything it writes to stderr lands on the splash.
// Closing it needs handle inheritance work (STARTF_USESTDHANDLES plus a null
// handle for the child) rather than the dup that Unix needs, and it cannot be
// verified without a Windows console. See the limits in SPLASH_REGRESSIONS.md.
func detachStderr() (restore func(), err error) {
	return func() {}, nil
}
