//go:build windows

package agent

func isSafeUpdateDataDir(string) bool {
	return true
}
