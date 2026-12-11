//go:build linux

package agent

import (
	"errors"
	"io"
	"log/slog"
	"os"
	"sort"
	"strings"

	"golang.org/x/sys/unix"
)

// cronForceFallback makes the walk resolve paths component by component, as
// on kernels without openat2. Test hook.
var cronForceFallback bool

// cronResolver opens paths beneath a root directory without following any
// symbolic link: with openat2 (RESOLVE_NO_SYMLINKS|RESOLVE_BENEATH) when
// the kernel has it, else one component at a time with O_NOFOLLOW.
type cronResolver struct {
	root    int
	openat2 bool
}

func newCronResolver(root string) (*cronResolver, error) {
	if root == "" {
		root = "/"
	}
	fd, err := unix.Open(root, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	r := &cronResolver{root: fd}
	if !cronForceFallback {
		probe, err := r.openat2At(".", unix.O_RDONLY|unix.O_DIRECTORY)
		if err == nil {
			_ = unix.Close(probe)
			r.openat2 = true
		} else if !errors.Is(err, unix.ENOSYS) && !errors.Is(err, unix.EPERM) {
			r.openat2 = true // openat2 exists; let each open report its own error
		}
	}
	return r, nil
}

func (r *cronResolver) close() { _ = unix.Close(r.root) }

func (r *cronResolver) openat2At(rel string, flags int) (int, error) {
	how := unix.OpenHow{
		Flags:   uint64(flags | unix.O_NOFOLLOW | unix.O_CLOEXEC),
		Resolve: unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_BENEATH,
	}
	for range 3 {
		fd, err := unix.Openat2(r.root, rel, &how)
		if !errors.Is(err, unix.EAGAIN) && !errors.Is(err, unix.EINTR) {
			return fd, err
		}
	}
	return -1, unix.EAGAIN
}

// open opens rel (relative, "/"-separated, no "." or "..") beneath the root.
func (r *cronResolver) open(rel string, flags int) (int, error) {
	if r.openat2 {
		return r.openat2At(rel, flags)
	}
	parts := strings.Split(rel, "/")
	dir, owned := r.root, false
	for _, part := range parts[:len(parts)-1] {
		fd, err := unix.Openat(dir, part, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if owned {
			_ = unix.Close(dir)
		}
		if err != nil {
			return -1, err
		}
		dir, owned = fd, true
	}
	fd, err := unix.Openat(dir, parts[len(parts)-1], flags|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if owned {
		_ = unix.Close(dir)
	}
	return fd, err
}

// cronFileFlags open a file for reading without following a symlink,
// blocking on a FIFO or taking a terminal.
const cronFileFlags = unix.O_RDONLY | unix.O_NOFOLLOW | unix.O_NONBLOCK | unix.O_NOCTTY | unix.O_CLOEXEC

// readCronFd checks that fd is a regular file and reads at most
// cronMaxFileBytes of it when content is set. It closes fd.
func readCronFd(fd int, name string, content bool) (cronRead, error) {
	f := os.NewFile(uintptr(fd), name)
	defer f.Close()
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return cronRead{}, err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG {
		return cronRead{}, errNotRegular
	}
	if !content {
		return cronRead{}, nil
	}
	data, err := io.ReadAll(io.LimitReader(f, cronMaxFileBytes+1))
	if err != nil {
		return cronRead{}, err
	}
	if len(data) > cronMaxFileBytes {
		return cronRead{data: data[:cronMaxFileBytes], cut: true}, nil
	}
	return cronRead{data: data}, nil
}

// listCronDir reads at most cronMaxDirNames names from a directory fd, in
// batches, sorted; more reports names left unread.
func listCronDir(fd int) (names []string, more bool, err error) {
	buf := make([]byte, 16<<10)
	for {
		n, err := unix.Getdents(fd, buf)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return nil, false, err
		}
		if n <= 0 {
			break
		}
		_, _, names = unix.ParseDirent(buf[:n], -1, names)
		if len(names) > cronMaxDirNames {
			names, more = names[:cronMaxDirNames], true
			break
		}
	}
	sort.Strings(names)
	return names, more, nil
}

// fileType returns the type bits of name in dir, without following it.
func fileType(dir int, name string) (uint32, error) {
	var st unix.Stat_t
	if err := unix.Fstatat(dir, name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return 0, err
	}
	return st.Mode, nil
}

// walkCronSources visits, in order: /etc/crontab, /etc/cron.d, the user
// crontabs of /var/spool/cron/crontabs, /var/spool/cron and /etc/crontabs,
// then the run-parts directories /etc/cron.{hourly,daily,weekly,monthly}.
// No symbolic link beneath root is followed: a source or entry that is one,
// or sits behind one, is reported unreadable. Missing sources are skipped.
func walkCronSources(root string, w cronWalk) {
	r, err := newCronResolver(root)
	if err != nil {
		slog.Debug("cron root not readable", "err", err)
		return
	}
	defer r.close()
	files := 0

	// countFile reports false (and the cut) once the file cap is reached.
	countFile := func() bool {
		if files >= cronMaxFiles {
			w.cut()
			return false
		}
		files++
		return true
	}

	// /etc/crontab
	if fd, err := r.open("etc/crontab", cronFileFlags); err == nil {
		if !countFile() {
			_ = unix.Close(fd)
			return
		}
		read, err := readCronFd(fd, "/etc/crontab", w.readContent)
		if err != nil {
			if !w.unreadable("/etc/crontab") {
				return
			}
		} else if !w.crontab(cronFile{path: "/etc/crontab", kind: cronSystem}, read) {
			return
		}
	} else if !errors.Is(err, unix.ENOENT) && !w.unreadable("/etc/crontab") {
		return
	}

	// openDir opens and lists a source directory; ok is false when it is
	// missing or unreadable (already reported), stop when the walk ends.
	openDir := func(path string) (fd int, names []string, ok, stop bool) {
		fd, err := r.open(strings.TrimPrefix(path, "/"), unix.O_RDONLY|unix.O_DIRECTORY)
		if errors.Is(err, unix.ENOENT) {
			return -1, nil, false, false
		}
		if err != nil {
			return -1, nil, false, !w.unreadable(path)
		}
		names, more, err := listCronDir(fd)
		if err != nil {
			_ = unix.Close(fd)
			return -1, nil, false, !w.unreadable(path)
		}
		if more {
			w.cut()
		}
		return fd, names, true, false
	}

	crontabDirs := []struct {
		path string
		kind cronSourceKind
	}{
		{"/etc/cron.d", cronSystem},
		{"/var/spool/cron/crontabs", cronUser},
		{"/var/spool/cron", cronUser},
		{"/etc/crontabs", cronUser},
	}
	for _, dir := range crontabDirs {
		dfd, names, ok, stop := openDir(dir.path)
		if stop {
			return
		}
		if !ok {
			continue
		}
		cont := func() bool {
			defer unix.Close(dfd)
			for _, name := range names {
				if !cronNameAccepted(name, dir.kind) {
					continue
				}
				path := dir.path + "/" + name
				mode, err := fileType(dfd, name)
				if errors.Is(err, unix.ENOENT) {
					continue
				}
				if err == nil && mode&unix.S_IFMT != unix.S_IFREG && mode&unix.S_IFMT != unix.S_IFLNK {
					continue // directories, FIFOs, sockets, devices
				}
				if err != nil || mode&unix.S_IFMT == unix.S_IFLNK {
					if !w.unreadable(path) {
						return false
					}
					continue
				}
				if !countFile() {
					return false
				}
				fd, err := unix.Openat(dfd, name, cronFileFlags, 0)
				var read cronRead
				if err == nil {
					read, err = readCronFd(fd, path, w.readContent)
				}
				if errors.Is(err, unix.ENOENT) {
					continue
				}
				if err != nil {
					if !w.unreadable(path) {
						return false
					}
					continue
				}
				f := cronFile{path: path, kind: dir.kind}
				if dir.kind == cronUser {
					f.user = name
				}
				if !w.crontab(f, read) {
					return false
				}
			}
			return true
		}()
		if !cont {
			return
		}
	}

	runParts := []struct{ path, schedule string }{
		{"/etc/cron.hourly", "@hourly"},
		{"/etc/cron.daily", "@daily"},
		{"/etc/cron.weekly", "@weekly"},
		{"/etc/cron.monthly", "@monthly"},
	}
	for _, dir := range runParts {
		dfd, names, ok, stop := openDir(dir.path)
		if stop {
			return
		}
		if !ok {
			continue
		}
		cont := func() bool {
			defer unix.Close(dfd)
			if !w.runParts(dir.path) {
				return false
			}
			for _, name := range names {
				if strings.HasPrefix(name, ".") {
					continue
				}
				mode, err := fileType(dfd, name)
				if errors.Is(err, unix.ENOENT) {
					continue
				}
				if err != nil || mode&unix.S_IFMT == unix.S_IFLNK {
					if !w.unreadable(dir.path + "/" + name) {
						return false
					}
					continue
				}
				if mode&unix.S_IFMT != unix.S_IFREG {
					continue
				}
				if !countFile() {
					return false
				}
				if !w.script(cronScript{dir: dir.path, name: name, schedule: dir.schedule, executable: mode&0o111 != 0}) {
					return false
				}
			}
			return true
		}()
		if !cont {
			return
		}
	}
}
