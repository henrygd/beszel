//go:build unix

package ghupdate

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// checkExecutableLocation resolves exePath (following symlinks) and refuses
// an executable that someone other than root or the user running the update
// could replace: the file and its directory must both be owned by root or by
// the effective user, and be writable by their owner only. It returns the
// resolved path, which is the file the update replaces.
func checkExecutableLocation(exePath string) (string, error) {
	resolved, err := filepath.EvalSymlinks(exePath)
	if err != nil {
		return "", fmt.Errorf("cannot resolve the executable %s: %w", exePath, err)
	}
	resolved, err = filepath.Abs(resolved)
	if err != nil {
		return "", err
	}
	info, err := os.Lstat(resolved)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("refusing to update: %s is not a regular file", resolved)
	}
	for _, path := range []string{resolved, filepath.Dir(resolved)} {
		if err := checkOwnerOnly(path); err != nil {
			return "", err
		}
	}
	return resolved, nil
}

func checkOwnerOnly(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return fmt.Errorf("refusing to update: cannot read the owner of %s", path)
	}
	uid := int(stat.Uid)
	if uid != 0 && uid != os.Geteuid() {
		return unsafeLocationError(path, fmt.Sprintf("owned by uid %d", uid))
	}
	if info.Mode().Perm()&0o022 != 0 {
		return unsafeLocationError(path, fmt.Sprintf("writable by group or others (mode %04o)", info.Mode().Perm()))
	}
	return nil
}

func unsafeLocationError(path, problem string) error {
	return fmt.Errorf("refusing to update: %s is %s; the executable and its directory must be owned by root "+
		"(or the user running update) and writable only by their owner. Re-run the install script, "+
		"or fix it with: chown root:root %s && chmod go-w %s", path, problem, path, path)
}
