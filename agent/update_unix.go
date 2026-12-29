//go:build !windows

package agent

import (
	"os"
	"syscall"
)

// isSafeUpdateDataDir rejects directories owned by another user when running as
// root so unprivileged accounts cannot swap temporary update directories.
func isSafeUpdateDataDir(path string) bool {
	return isSafeUpdateDataDirForEuid(path, os.Geteuid())
}

func isSafeUpdateDataDirForEuid(path string, euid int) bool {
	if euid != 0 {
		return true
	}
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return true
	}
	return st.Uid == 0
}
