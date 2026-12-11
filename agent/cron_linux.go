//go:build linux

package agent

import (
	"errors"
	"io"
	"log/slog"
	"os"
	"path"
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

// lstat returns the mode of rel beneath the root without following a
// symbolic link, the final component included.
func (r *cronResolver) lstat(rel string) (uint32, error) {
	dir, name := path.Split(rel)
	dfd := r.root
	if dir != "" {
		fd, err := r.open(strings.TrimSuffix(dir, "/"), unix.O_RDONLY|unix.O_DIRECTORY)
		if err != nil {
			return 0, err
		}
		defer unix.Close(fd)
		dfd = fd
	}
	return fileType(dfd, name)
}

// linkTarget returns the cleaned host path a symbolic link at rel points
// to, read with readlink and never followed; ok is false when rel is not a
// symbolic link.
func (r *cronResolver) linkTarget(rel string) (target string, ok bool) {
	dir, name := path.Split(rel)
	dfd := r.root
	if dir != "" {
		fd, err := r.open(strings.TrimSuffix(dir, "/"), unix.O_RDONLY|unix.O_DIRECTORY)
		if err != nil {
			return "", false
		}
		defer unix.Close(fd)
		dfd = fd
	}
	if mode, err := fileType(dfd, name); err != nil || mode&unix.S_IFMT != unix.S_IFLNK {
		return "", false
	}
	buf := make([]byte, 4096)
	n, err := unix.Readlinkat(dfd, name, buf)
	if err != nil || n >= len(buf) {
		return "", false
	}
	target = string(buf[:n])
	if !path.IsAbs(target) {
		target = path.Join("/"+dir, target)
	}
	return path.Clean(target), true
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

	// Debian's run-parts name rule applies on Debian, Ubuntu and Alpine.
	debianNames := false
	for _, marker := range []string{"etc/debian_version", "etc/alpine-release"} {
		if _, err := r.lstat(marker); err == nil {
			debianNames = true
		}
	}

	// /etc/crontab: its type is checked through an O_PATH descriptor (which
	// opens nothing for reading) before it is opened for reading.
	crontabType := func() error {
		fd, err := r.open("etc/crontab", unix.O_PATH)
		if err != nil {
			return err
		}
		defer unix.Close(fd)
		var st unix.Stat_t
		if err := unix.Fstat(fd, &st); err != nil {
			return err
		}
		if st.Mode&unix.S_IFMT != unix.S_IFREG {
			return errNotRegular
		}
		return nil
	}
	err = crontabType()
	var fd int
	if err == nil {
		fd, err = r.open("etc/crontab", cronFileFlags)
	}
	if err == nil {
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

	// A user crontab directory that is a symbolic link to another user
	// crontab directory that is read (Alpine links /var/spool/cron/crontabs
	// to /etc/crontabs) is skipped silently: that source is listed on its
	// own. Any other symlinked source directory is unreadable.
	userDirs := []string{"/var/spool/cron/crontabs", "/var/spool/cron", "/etc/crontabs"}
	isUserDir := func(dir string) bool {
		for _, d := range userDirs {
			if d == dir {
				return true
			}
		}
		return false
	}
	linksToReadSource := func(dir string) bool {
		if !isUserDir(dir) {
			return false
		}
		target, ok := r.linkTarget(strings.TrimPrefix(dir, "/"))
		if !ok || target == dir {
			return false
		}
		for _, other := range userDirs {
			if other == target {
				fd, err := r.open(strings.TrimPrefix(other, "/"), unix.O_RDONLY|unix.O_DIRECTORY)
				if err != nil {
					return false
				}
				_ = unix.Close(fd)
				return true
			}
		}
		return false
	}

	// openDir opens and lists a source directory; ok is false when it is
	// missing or unreadable (already reported), stop when the walk ends.
	openDir := func(dirPath string) (fd int, names []string, ok, stop bool) {
		fd, err := r.open(strings.TrimPrefix(dirPath, "/"), unix.O_RDONLY|unix.O_DIRECTORY)
		if errors.Is(err, unix.ENOENT) {
			return -1, nil, false, false
		}
		if err != nil {
			if linksToReadSource(dirPath) {
				return -1, nil, false, false
			}
			return -1, nil, false, !w.unreadable(dirPath)
		}
		names, more, err := listCronDir(fd)
		if err != nil {
			_ = unix.Close(fd)
			return -1, nil, false, !w.unreadable(dirPath)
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
				// /var/spool/cron/crontabs is its own source (or a link to one).
				if dir.path == "/var/spool/cron" && name == "crontabs" {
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
			listed := 0
			for _, name := range names {
				if strings.HasPrefix(name, ".") {
					continue
				}
				mode, err := fileType(dfd, name)
				if errors.Is(err, unix.ENOENT) {
					continue
				}
				if err != nil {
					if !w.unreadable(dir.path + "/" + name) {
						return false
					}
					continue
				}
				// Packages install symbolic links here too: they are listed
				// by name like the others and never followed, so only the
				// name rule can disable them.
				isLink := mode&unix.S_IFMT == unix.S_IFLNK
				if mode&unix.S_IFMT != unix.S_IFREG && !isLink {
					continue
				}
				// Scripts beyond the per-directory cap are not listed, and
				// so do not use the file budget of later sources.
				if listed == cronMaxPerFile {
					w.cut()
					return true
				}
				listed++
				if !countFile() {
					return false
				}
				script := cronScript{dir: dir.path, name: name, schedule: dir.schedule,
					executable: isLink || mode&0o111 != 0, debianNames: debianNames}
				if !w.script(script) {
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
