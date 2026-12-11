package agent

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"unicode"

	"github.com/henrygd/beszel/agent/utils"
	"github.com/henrygd/beszel/internal/common"
)

// Caps of the cron answer. Anything cut sets CronAnswer.Truncated.
const (
	cronMaxEntries    = 300
	cronMaxCommand    = 500
	cronMaxSchedule   = 100
	cronMaxUser       = 64
	cronMaxSource     = 200
	cronMaxUnreadable = 64
	cronMaxFiles      = 256
	cronMaxFileBytes  = 1 << 20
)

// errCronDisabled is answered to GetCronJobs when SKIP_CRON=true.
var errCronDisabled = errors.New("cron disabled by setting")

// errNotRegular is returned for a source that is not a regular file.
var errNotRegular = errors.New("not a regular file")

// GetCronJobsHandler answers the machine's cron jobs. It ignores any request
// data and reads only the fixed cron sources.
type GetCronJobsHandler struct{}

func (h *GetCronJobsHandler) Handle(hctx *HandlerContext) error {
	if settingTrue("SKIP_CRON") {
		return errCronDisabled
	}
	return hctx.SendResponse(readCronJobs(cronHostRoot()), hctx.RequestID)
}

var cronHostRootWarning sync.Once

// cronHostRoot returns the HOST_ROOT setting, cleaned, or "" when unset or
// not an absolute path (warned about once).
func cronHostRoot() string {
	root, _ := utils.GetEnv("HOST_ROOT")
	if root == "" {
		return ""
	}
	if !filepath.IsAbs(root) {
		cronHostRootWarning.Do(func() {
			slog.Warn("HOST_ROOT ignored: not an absolute path", "value", root)
		})
		return ""
	}
	root = filepath.Clean(root)
	if root == "/" {
		return ""
	}
	return root
}

// cronSourceKind tells how lines of a source are laid out.
type cronSourceKind int

const (
	cronSystem cronSourceKind = iota // schedule, user, command
	cronUser                         // schedule, command; user = file name
)

// cronFile is one candidate source file, path as seen by the host.
type cronFile struct {
	path string
	kind cronSourceKind
	user string
}

// walkCronSources calls file for each candidate file in order, and
// unreadable for each source that exists but cannot be listed or is not a
// regular file. Missing sources are not reported. A callback returning
// false stops the walk.
func walkCronSources(root string, file func(cronFile) bool, unreadable func(string) bool) {
	// /etc/crontab: a symlink or a non-regular file counts as unreadable.
	if info, err := os.Lstat(root + "/etc/crontab"); err == nil {
		if !info.Mode().IsRegular() {
			if !unreadable("/etc/crontab") {
				return
			}
		} else if !file(cronFile{path: "/etc/crontab", kind: cronSystem}) {
			return
		}
	} else if !os.IsNotExist(err) {
		if !unreadable("/etc/crontab") {
			return
		}
	}

	dirs := []struct {
		path string
		kind cronSourceKind
	}{
		{"/etc/cron.d", cronSystem},
		{"/var/spool/cron/crontabs", cronUser},
		{"/var/spool/cron", cronUser},
	}
	for _, dir := range dirs {
		info, err := os.Lstat(root + dir.path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || !info.IsDir() {
			if !unreadable(dir.path) {
				return
			}
			continue
		}
		// os.ReadDir sorts by name and does not follow entries.
		entries, err := os.ReadDir(root + dir.path)
		if err != nil {
			if !unreadable(dir.path) {
				return
			}
			continue
		}
		for _, entry := range entries {
			name := entry.Name()
			if !entry.Type().IsRegular() || !cronNameAccepted(name, dir.kind) {
				continue
			}
			f := cronFile{path: path.Join(dir.path, name), kind: dir.kind}
			if dir.kind == cronUser {
				f.user = name
			}
			if !file(f) {
				return
			}
		}
	}
}

// cronNameAccepted skips the names cron skips: in /etc/cron.d, any name
// with a dot or ending in "~"; in spool directories, hidden names and names
// ending in "~" (user names may contain dots).
func cronNameAccepted(name string, kind cronSourceKind) bool {
	if strings.HasSuffix(name, "~") || strings.HasPrefix(name, ".") {
		return false
	}
	return kind == cronUser || !strings.Contains(name, ".")
}

// cronRead is the bounded content of one source file.
type cronRead struct {
	data []byte
	cut  bool // the file was longer than cronMaxFileBytes
}

// readCronFile reads at most cronMaxFileBytes of a regular file without
// following a symlink and without blocking on a FIFO.
func readCronFile(name string) (cronRead, error) {
	f, err := openCronFile(name)
	if err != nil {
		return cronRead{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return cronRead{}, err
	}
	if !info.Mode().IsRegular() {
		return cronRead{}, errNotRegular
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

// cronAvailable reports whether at least one cron source exists and opens
// as a regular file. It reads no content.
func cronAvailable(root string) bool {
	found := false
	files := 0
	walkCronSources(root, func(f cronFile) bool {
		files++
		if file, err := openCronFile(root + f.path); err == nil {
			info, err := file.Stat()
			found = err == nil && info.Mode().IsRegular()
			_ = file.Close()
		}
		return !found && files < cronMaxFiles
	}, func(string) bool { return true })
	return found
}

// readCronJobs reads the cron sources under root (the HOST_ROOT prefix, ""
// for none) and returns their jobs, disabled jobs and environment lines.
func readCronJobs(root string) common.CronAnswer {
	answer := common.CronAnswer{Entries: []common.CronEntry{}, Unreadable: []string{}}
	files := 0

	addUnreadable := func(source string) bool {
		if len(answer.Unreadable) >= cronMaxUnreadable {
			answer.Truncated = true
			return true
		}
		cleaned, cut := cronClean(source, cronMaxSource)
		answer.Truncated = answer.Truncated || cut
		answer.Unreadable = append(answer.Unreadable, cleaned)
		return true
	}

	walkCronSources(root, func(f cronFile) bool {
		if files >= cronMaxFiles {
			answer.Truncated = true
			return false
		}
		files++
		read, err := readCronFile(root + f.path)
		if err != nil {
			return addUnreadable(f.path)
		}
		if read.cut {
			answer.Truncated = true
		}
		source, cut := cronClean(f.path, cronMaxSource)
		answer.Truncated = answer.Truncated || cut
		user, cut := cronClean(f.user, cronMaxUser)
		answer.Truncated = answer.Truncated || cut

		data := read.data
		for lineNo := 1; len(data) > 0; lineNo++ {
			var line []byte
			if i := bytes.IndexByte(data, '\n'); i >= 0 {
				line, data = data[:i], data[i+1:]
			} else {
				line, data = data, nil
			}
			entry, ok := parseCronLine(string(line), f.kind)
			if !ok {
				continue
			}
			if len(answer.Entries) >= cronMaxEntries {
				answer.Truncated = true
				return false
			}
			entry.Source = source
			entry.Line = lineNo
			if f.kind == cronUser {
				entry.User = user
			}
			var cuts [3]bool
			entry.User, cuts[0] = cronClean(entry.User, cronMaxUser)
			entry.Schedule, cuts[1] = cronClean(entry.Schedule, cronMaxSchedule)
			entry.Command, cuts[2] = cronClean(entry.Command, cronMaxCommand)
			answer.Truncated = answer.Truncated || cuts[0] || cuts[1] || cuts[2]
			answer.Entries = append(answer.Entries, entry)
		}
		return true
	}, addUnreadable)
	return answer
}

// cronSecretMarkers mark an environment variable whose value is hidden.
var cronSecretMarkers = []string{"KEY", "TOKEN", "SECRET", "PASSWORD", "PASSWD", "CREDENTIAL"}

// cronKeywords are the @ schedules cron accepts.
var cronKeywords = map[string]bool{
	"@reboot": true, "@yearly": true, "@annually": true, "@monthly": true,
	"@weekly": true, "@daily": true, "@midnight": true, "@hourly": true,
}

// parseCronLine parses one line. It returns false for blank lines, plain
// comments and lines that are neither a job nor an environment line.
func parseCronLine(line string, kind cronSourceKind) (common.CronEntry, bool) {
	line = strings.Trim(line, " \t\r")
	if line == "" {
		return common.CronEntry{}, false
	}
	if line[0] == '#' {
		entry, ok := parseCronJob(strings.Trim(line[1:], " \t\r"), kind)
		entry.Disabled = true
		return entry, ok
	}
	if entry, ok := parseCronEnv(line); ok {
		return entry, true
	}
	return parseCronJob(line, kind)
}

// parseCronEnv parses NAME=value or NAME = value; quotes are kept.
func parseCronEnv(line string) (common.CronEntry, bool) {
	i := 0
	for i < len(line) && (line[i] == '_' || isASCIILetter(line[i]) || (i > 0 && line[i] >= '0' && line[i] <= '9')) {
		i++
	}
	if i == 0 {
		return common.CronEntry{}, false
	}
	name := line[:i]
	rest := strings.TrimLeft(line[i:], " \t")
	if !strings.HasPrefix(rest, "=") {
		return common.CronEntry{}, false
	}
	value := strings.TrimLeft(rest[1:], " \t")
	upper := strings.ToUpper(name)
	for _, marker := range cronSecretMarkers {
		if strings.Contains(upper, marker) {
			value = "<hidden>"
			break
		}
	}
	return common.CronEntry{Command: name + "=" + value, Env: true}, true
}

// parseCronJob parses "schedule [user] command", the schedule being five
// fields or an @keyword. Minute and hour fields take no names, as in cron.
func parseCronJob(line string, kind cronSourceKind) (common.CronEntry, bool) {
	var entry common.CronEntry
	field, rest := cronNextField(line)
	if strings.HasPrefix(field, "@") {
		if !cronKeywords[strings.ToLower(field)] {
			return entry, false
		}
		entry.Schedule = field
	} else {
		fields := make([]string, 0, 5)
		for i := range 5 {
			if i > 0 {
				field, rest = cronNextField(rest)
			}
			if !cronScheduleField(field, i < 2) {
				return entry, false
			}
			fields = append(fields, field)
		}
		entry.Schedule = strings.Join(fields, " ")
	}
	if kind == cronSystem {
		entry.User, rest = cronNextField(rest)
		if entry.User == "" {
			return entry, false
		}
	}
	entry.Command = strings.Trim(rest, " \t")
	if entry.Command == "" {
		return entry, false
	}
	return entry, true
}

// cronNextField splits off the next whitespace-separated field.
func cronNextField(s string) (string, string) {
	s = strings.TrimLeft(s, " \t")
	end := strings.IndexAny(s, " \t")
	if end < 0 {
		return s, ""
	}
	return s[:end], s[end:]
}

// cronScheduleField accepts 0-9 * / , - and, unless numericOnly, letters.
func cronScheduleField(field string, numericOnly bool) bool {
	if field == "" {
		return false
	}
	for i := 0; i < len(field); i++ {
		c := field[i]
		switch {
		case c >= '0' && c <= '9', c == '*', c == '/', c == ',', c == '-':
		case !numericOnly && isASCIILetter(c):
		default:
			return false
		}
	}
	return true
}

func isASCIILetter(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// cronClean makes s valid UTF-8 without control characters (tab kept) and
// cuts it to max characters; cut reports a cut.
func cronClean(s string, max int) (cleaned string, cut bool) {
	s = strings.ToValidUTF8(s, "�")
	var b strings.Builder
	count := 0
	for _, r := range s {
		if r != '\t' && unicode.IsControl(r) {
			continue
		}
		if count == max {
			return b.String(), true
		}
		b.WriteRune(r)
		count++
	}
	return b.String(), false
}
