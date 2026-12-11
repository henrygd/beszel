//go:build testing

package health

// SetPathsForTest makes Update, Check and CleanUp use paths instead of the
// host-wide health file, so tests never touch a running agent's file. Call the
// returned function to restore the previous paths. Not safe for parallel tests.
func SetPathsForTest(paths ...string) (restore func()) {
	previous := healthFiles
	healthFiles = paths
	return func() { healthFiles = previous }
}
