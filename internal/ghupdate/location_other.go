//go:build !unix

package ghupdate

// checkExecutableLocation has no ownership check on this platform.
func checkExecutableLocation(exePath string) (string, error) {
	return exePath, nil
}
