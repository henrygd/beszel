package agent

import (
	"errors"
	"log/slog"
	"path/filepath"
	"regexp"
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
	cronMaxDirNames   = 4096
	cronMaxPerFile    = 100       // entries from one file or run-parts directory
	cronMaxBytes      = 192 << 10 // estimated answer size, under the caller's 256 KiB
	cronEntryOverhead = 16        // CBOR keys, line number and flags of one entry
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

// cronHostRoot returns the HOST_ROOT setting, cleaned, or "" when unset, "/"
// or not an absolute path (warned about once).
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

// cronFile is one crontab file, path as seen by the host.
type cronFile struct {
	path string
	kind cronSourceKind
	user string
}

// cronRead is the bounded content of one crontab file.
type cronRead struct {
	data []byte
	cut  bool // the file was longer than cronMaxFileBytes
}

// cronScript is one entry of a run-parts directory (/etc/cron.daily...).
// It is listed by name only; the file is never opened.
type cronScript struct {
	dir      string // directory path as seen by the host
	name     string
	schedule string // @hourly, @daily, @weekly or @monthly
	// executable: any execute bit set; true for a symbolic link, whose
	// target is never looked at.
	executable bool
	// debianNames applies Debian's run-parts name rule (Debian, Ubuntu,
	// Alpine); otherwise the rule of cronie's run-parts (RHEL, Fedora...).
	debianNames bool
}

// disabled reports whether run-parts would skip the script.
func (s cronScript) disabled() bool {
	if !s.executable {
		return true
	}
	if s.debianNames {
		return !cronRunPartsName.MatchString(s.name)
	}
	for _, suffix := range cronRunPartsSkipped {
		if strings.HasSuffix(s.name, suffix) {
			return true
		}
	}
	return false
}

// cronRunPartsSkipped are the name endings cronie's run-parts skips.
var cronRunPartsSkipped = []string{"~", ",", ".rpmsave", ".rpmorig", ".rpmnew", ".swp", ",v"}

// cronWalk receives what walkCronSources finds, in source order. Each
// callback returns false to stop the walk.
type cronWalk struct {
	// readContent reads crontab files; when false they are only opened.
	readContent bool
	crontab     func(f cronFile, content cronRead) bool
	// runParts is called when a run-parts directory could be listed.
	runParts   func(dir string) bool
	script     func(s cronScript) bool
	unreadable func(path string) bool
	// cut is called when a cap of the walk itself cut something.
	cut func()
}

// cronNameAccepted skips the names cron skips: in /etc/cron.d, any name
// with a dot or ending in "~"; in user crontab directories, hidden names and
// names ending in "~" (user names may contain dots).
func cronNameAccepted(name string, kind cronSourceKind) bool {
	if strings.HasSuffix(name, "~") || strings.HasPrefix(name, ".") {
		return false
	}
	return kind == cronUser || !strings.Contains(name, ".")
}

// cronRunPartsName is Debian run-parts' rule for the scripts it runs.
var cronRunPartsName = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// cronAvailable reports whether at least one cron source exists and is
// readable: a crontab file that opens as a regular file, or a run-parts
// directory that can be listed. It reads no file content.
func cronAvailable(root string) bool {
	found := false
	stop := func() bool { found = true; return false }
	walkCronSources(root, cronWalk{
		crontab:    func(cronFile, cronRead) bool { return stop() },
		runParts:   func(string) bool { return stop() },
		script:     func(cronScript) bool { return true },
		unreadable: func(string) bool { return true },
		cut:        func() {},
	})
	return found
}

// readCronJobs reads the cron sources under root (the HOST_ROOT prefix, ""
// for none) and returns their jobs, disabled jobs and environment lines.
func readCronJobs(root string) common.CronAnswer {
	return readCronJobsWith(func(w cronWalk) { walkCronSources(root, w) })
}

// readCronJobsWith builds the answer from what walk reports.
func readCronJobsWith(walk func(cronWalk)) common.CronAnswer {
	answer := common.CronAnswer{Entries: []common.CronEntry{}, Unreadable: []string{}}
	clean := func(s string, max int) string {
		cleaned, cut := cronClean(s, max)
		answer.Truncated = answer.Truncated || cut
		return cleaned
	}
	// size estimates the encoded answer; the walk stops before it passes
	// cronMaxBytes, as the caps count characters, not bytes.
	size := 0
	fits := func(n int) bool {
		if size+n > cronMaxBytes {
			answer.Truncated = true
			return false
		}
		size += n
		return true
	}
	// add appends an entry, or reports false once the entries cap or the
	// byte budget is reached.
	add := func(entry common.CronEntry) bool {
		if len(answer.Entries) >= cronMaxEntries {
			answer.Truncated = true
			return false
		}
		entry.Source = clean(entry.Source, cronMaxSource)
		entry.User = clean(entry.User, cronMaxUser)
		entry.Schedule = clean(entry.Schedule, cronMaxSchedule)
		entry.Command = clean(entry.Command, cronMaxCommand)
		if !fits(len(entry.Source) + len(entry.User) + len(entry.Schedule) + len(entry.Command) + cronEntryOverhead) {
			return false
		}
		answer.Entries = append(answer.Entries, entry)
		return true
	}
	// perSource counts the entries of the current file or run-parts directory.
	perSource := map[string]int{}
	seenUnreadable := map[string]bool{}

	walk(cronWalk{
		readContent: true,
		crontab: func(f cronFile, read cronRead) bool {
			answer.Truncated = answer.Truncated || read.cut
			data := read.data
			count := 0
			for lineNo := 1; len(data) > 0; lineNo++ {
				var line []byte
				if i := indexNewline(data); i >= 0 {
					line, data = data[:i], data[i+1:]
				} else {
					line, data = data, nil
				}
				entry, ok := parseCronLine(string(line), f.kind)
				if !ok {
					continue
				}
				entry.Source = f.path
				entry.Line = lineNo
				if f.kind == cronUser {
					entry.User = f.user
				}
				if count == cronMaxPerFile {
					answer.Truncated = true
					return true // later sources are still read
				}
				if !add(entry) {
					return false
				}
				count++
			}
			return true
		},
		runParts: func(string) bool { return true },
		script: func(s cronScript) bool {
			if perSource[s.dir] == cronMaxPerFile {
				answer.Truncated = true
				return true
			}
			perSource[s.dir]++
			return add(common.CronEntry{
				Source:   s.dir,
				User:     "root",
				Schedule: s.schedule,
				Command:  s.dir + "/" + s.name,
				Disabled: s.disabled(),
			})
		},
		unreadable: func(source string) bool {
			source = clean(source, cronMaxSource)
			if seenUnreadable[source] {
				return true
			}
			if len(answer.Unreadable) >= cronMaxUnreadable {
				answer.Truncated = true
				return true
			}
			if !fits(len(source) + 2) {
				return false
			}
			seenUnreadable[source] = true
			answer.Unreadable = append(answer.Unreadable, source)
			return true
		},
		cut: func() { answer.Truncated = true },
	})
	return answer
}

func indexNewline(data []byte) int {
	for i, c := range data {
		if c == '\n' {
			return i
		}
	}
	return -1
}

// cronSecretMarkers mark an environment variable whose value is hidden.
var cronSecretMarkers = []string{
	"KEY", "TOKEN", "SECRET", "PASS", "PWD", "AUTH", "BEARER", "COOKIE",
	"PRIVATE", "DSN", "CREDENTIAL", "WEBHOOK", "SALT",
}

// cronURLPassword finds a scheme://user:password@ userinfo. The password
// may hold any character but @ (a / or a space included); this may also
// hide a value such as https://host:8080/path@x, which errs on the safe side.
var cronURLPassword = regexp.MustCompile(`[A-Za-z][A-Za-z0-9+.\-]*://[^\s@]*:[^@]*@`)

// cronSecret reports whether an environment line's value must be hidden.
func cronSecret(name, value string) bool {
	upper := strings.ToUpper(name)
	for _, marker := range cronSecretMarkers {
		if strings.Contains(upper, marker) {
			return true
		}
	}
	return cronURLPassword.MatchString(value)
}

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
		if ok && cronExampleLine(entry) {
			return common.CronEntry{}, false
		}
		entry.Disabled = true
		return entry, ok
	}
	if entry, ok := parseCronEnv(line); ok {
		return entry, true
	}
	return parseCronJob(line, kind)
}

// cronExampleLine recognises the commented example of the stock
// /etc/crontab of Debian, Ubuntu and RHEL:
// "# *  *  *  *  * user-name command to be executed".
func cronExampleLine(entry common.CronEntry) bool {
	return entry.User == "user-name" || strings.HasPrefix(entry.Command, "command to be executed")
}

// parseCronEnv parses NAME=value or NAME = value, the name possibly quoted
// as cron allows; quotes are kept as written.
func parseCronEnv(line string) (common.CronEntry, bool) {
	var name, written, rest string
	if line[0] == '"' || line[0] == '\'' {
		end := strings.IndexByte(line[1:], line[0])
		if end <= 0 {
			return common.CronEntry{}, false
		}
		name, written, rest = line[1:1+end], line[:end+2], line[end+2:]
	} else {
		i := 0
		for i < len(line) && (line[i] == '_' || isASCIILetter(line[i]) || (i > 0 && isASCIIDigit(line[i]))) {
			i++
		}
		if i == 0 {
			return common.CronEntry{}, false
		}
		name, written, rest = line[:i], line[:i], line[i:]
	}
	rest = strings.TrimLeft(rest, " \t")
	if !strings.HasPrefix(rest, "=") {
		return common.CronEntry{}, false
	}
	value := strings.TrimLeft(rest[1:], " \t")
	if cronSecret(name, value) {
		value = "<hidden>"
	}
	return common.CronEntry{Command: written + "=" + value, Env: true}, true
}

// parseCronJob parses "schedule [user] command", the schedule being five
// fields or an @keyword.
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
			if !cronScheduleField(field, i >= 3) {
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

// cronScheduleField accepts one of the five schedule fields: made of
// 0-9 * / , - ~ (~ for cronie's random ranges) and, in the month and
// day-of-week fields (named), letters; with at least one digit or *, or a
// letter in a named field, so a line of dashes is not a schedule.
func cronScheduleField(field string, named bool) bool {
	meaningful := false
	for i := 0; i < len(field); i++ {
		c := field[i]
		switch {
		case isASCIIDigit(c), c == '*':
			meaningful = true
		case c == '/', c == ',', c == '-', c == '~':
		case named && isASCIILetter(c):
			meaningful = true
		default:
			return false
		}
	}
	return meaningful
}

func isASCIILetter(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isASCIIDigit(c byte) bool {
	return c >= '0' && c <= '9'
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
