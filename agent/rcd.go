package agent

// Parsing helpers for OpenBSD rc.d(8) services (see systemd_openbsd.go).
// They have no build constraint so their tests run on every platform.

import (
	"bufio"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// rcProcess is one line of `ps -axww -o pid=,ppid=,rss=,cputime=,comm=,lstart=,command=`.
type rcProcess struct {
	pid   int
	ppid  int
	rssKB uint64
	cpu   time.Duration
	comm  string
	start time.Time
	args  []string
}

// rcPsArgs are the ps(1) arguments whose output parseRcProcesses expects.
var rcPsArgs = []string{"-axww", "-o", "pid=,ppid=,rss=,cputime=,comm=,lstart=,command="}

// parseRcProcesses parses the output of ps with rcPsArgs. lstart is always five
// fields ("Wed Nov 25 14:37:01 2026") and command is last, so the line can be
// split on whitespace.
func parseRcProcesses(out string, loc *time.Location) []rcProcess {
	var procs []rcProcess
	scanner := bufio.NewScanner(strings.NewReader(out))
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		f := strings.Fields(scanner.Text())
		if len(f) < 11 {
			continue
		}
		pid, err1 := strconv.Atoi(f[0])
		ppid, err2 := strconv.Atoi(f[1])
		rss, err3 := strconv.ParseUint(f[2], 10, 64)
		cpu, ok := parseCPUTime(f[3])
		if err1 != nil || err2 != nil || err3 != nil || !ok {
			continue
		}
		start, err := time.ParseInLocation("Mon Jan _2 15:04:05 2006", strings.Join(f[5:10], " "), loc)
		if err != nil {
			continue
		}
		args := f[10:]
		// ps appends " (comm)" to the arguments of processes that changed their title
		// (setproctitle); pgrep, used by rcctl, matches the arguments without it
		if n := len(args); n > 1 && args[n-1] == "("+f[4]+")" {
			args = args[:n-1]
		}
		procs = append(procs, rcProcess{pid: pid, ppid: ppid, rssKB: rss, cpu: cpu, comm: f[4], start: start, args: args})
	}
	return procs
}

// parseCPUTime parses ps cputime: "M:SS.cc" on OpenBSD, also "[D-]HH:MM:SS[.cc]".
func parseCPUTime(s string) (time.Duration, bool) {
	var days int64
	if d, rest, found := strings.Cut(s, "-"); found {
		n, err := strconv.ParseInt(d, 10, 64)
		if err != nil {
			return 0, false
		}
		days, s = n, rest
	}
	parts := strings.Split(s, ":")
	if len(parts) < 2 || len(parts) > 3 {
		return 0, false
	}
	sec, err := strconv.ParseFloat(parts[len(parts)-1], 64)
	if err != nil {
		return 0, false
	}
	total := float64(days)*86400 + sec
	mult := 60.0
	for i := len(parts) - 2; i >= 0; i-- {
		n, err := strconv.ParseInt(parts[i], 10, 64)
		if err != nil {
			return 0, false
		}
		total += float64(n) * mult
		mult *= 60
	}
	return time.Duration(total * float64(time.Second)), true
}

// rcScript holds what is needed from an rc.d script to find its processes.
type rcScript struct {
	path        string
	description string
	daemon      string
	flags       string // daemon_flags default of the script (rcctl get gives the effective value)
	pexp        string // raw pexp, see processPattern
	reqs        []string
	noReload    bool // rc_reload=NO
	noStop      bool // rc_stop=NO
}

// parseRcScript reads the daemon, daemon_flags, pexp, rc_reqs, rc_reload and rc_stop
// assignments of an rc.d script, and its first comment line as description (skipping
// the shebang and $OpenBSD$ tag). Values are taken literally.
func parseRcScript(scriptPath, content string) rcScript {
	s := rcScript{path: scriptPath}
	scanner := bufio.NewScanner(strings.NewReader(content))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if comment, found := strings.CutPrefix(line, "#"); found {
			comment = strings.TrimSpace(comment)
			if s.description == "" && s.daemon == "" && comment != "" && !strings.HasPrefix(comment, "!") && !strings.HasPrefix(comment, "$OpenBSD") {
				s.description = comment
			}
			continue
		}
		key, value, found := strings.Cut(line, "=")
		if !found || strings.ContainsAny(key, " \t") {
			continue
		}
		value = strings.Trim(strings.TrimSpace(value), `"'`)
		switch key {
		case "daemon":
			s.daemon = value
		case "daemon_flags":
			s.flags = value
		case "pexp":
			s.pexp = value
		case "rc_reqs":
			s.reqs = strings.Fields(value)
		case "rc_reload":
			s.noReload = value == "NO"
		case "rc_stop":
			s.noStop = value == "NO"
		}
	}
	return s
}

var (
	rcCondVar = regexp.MustCompile(`\$\{(\w+):\+((?:[^{}]|\$\{\w+\})*)\}`)
	rcVar     = regexp.MustCompile(`\$\{(\w+)\}|\$(\w+)`)
)

// expandRcVars expands the shell variables of an rc.d value: ${var}, $var and
// ${var:+word}. ok is false if a variable is not in vars.
func expandRcVars(s string, vars map[string]string) (expanded string, ok bool) {
	ok = true
	lookup := func(name string) string {
		v, known := vars[name]
		ok = ok && known
		return v
	}
	s = rcCondVar.ReplaceAllStringFunc(s, func(m string) string {
		sub := rcCondVar.FindStringSubmatch(m)
		if lookup(sub[1]) == "" {
			return ""
		}
		return sub[2]
	})
	s = rcVar.ReplaceAllStringFunc(s, func(m string) string {
		sub := rcVar.FindStringSubmatch(m)
		return lookup(sub[1] + sub[2])
	})
	return s, ok
}

// processPattern returns the regular expression rc.subr(8) passes to pgrep -xf to
// find the service process: pexp, "${daemon}${daemon_flags:+ ${daemon_flags}}" by
// default, matched against the whole command line. flags is the effective
// daemon_flags. It returns nil for services without a process or a usable pexp.
func (s rcScript) processPattern(flags string) *regexp.Regexp {
	pexp := s.pexp
	if pexp == "" {
		if s.daemon == "" || slices.Contains(rcNoProcessDaemons, s.daemon) {
			return nil
		}
		pexp = "${daemon}${daemon_flags:+ ${daemon_flags}}"
	}
	expanded, ok := expandRcVars(pexp, map[string]string{"daemon": s.daemon, "daemon_flags": flags})
	if !ok {
		return nil
	}
	re, err := regexp.Compile("^(?:" + expanded + ")$")
	if err != nil {
		return nil
	}
	return re
}

// rcNoProcessDaemons are daemon values of rc.d scripts that run no process (pseudo
// services whose state comes only from their rc_check).
var rcNoProcessDaemons = []string{"/usr/bin/true", "/bin/true", "/usr/bin/false", "/bin/false", ":"}

// programs returns the program paths of the service (daemon, and pexp when it starts
// with a plain path), used for its syslog tags and man pages, and to find its
// processes when processPattern finds none.
func (s rcScript) programs() []string {
	var progs []string
	for _, p := range []string{firstField(s.daemon), firstField(s.pexp)} {
		if strings.HasPrefix(p, "/") && !strings.ContainsAny(p, `$*?[](){}|\+^`) && !slices.Contains(progs, p) && !slices.Contains(rcNoProcessDaemons, p) {
			progs = append(progs, p)
		}
	}
	return progs
}

func firstField(s string) string {
	if f := strings.Fields(s); len(f) > 0 {
		return f[0]
	}
	return ""
}

// commMatches compares a ps comm (truncated by the kernel) with a program name.
func commMatches(comm, program string) bool {
	name := path.Base(program)
	return comm == name || (len(comm) >= 15 && strings.HasPrefix(name, comm))
}

// matchRcProcesses returns the processes of a service and all of their descendants:
// the ones matching its process pattern like rcctl does, or else the ones running one
// of its programs (directly, or through an interpreter such as ksh or python).
// mainPID is the oldest process whose parent is not part of the service.
func matchRcProcesses(procs []rcProcess, s rcScript, flags string) (matched []rcProcess, mainPID int) {
	in := make(map[int]bool)
	if re := s.processPattern(flags); re != nil {
		for _, p := range procs {
			if re.MatchString(strings.Join(p.args, " ")) {
				in[p.pid] = true
			}
		}
	}
	if progs := s.programs(); len(in) == 0 {
		for _, p := range procs {
			for _, prog := range progs {
				if commMatches(p.comm, prog) || (len(p.args) > 0 && p.args[0] == prog) || (len(p.args) > 1 && p.args[1] == prog) {
					in[p.pid] = true
					break
				}
			}
		}
	}
	if len(in) == 0 {
		return nil, 0
	}
	for added := true; added; {
		added = false
		for _, p := range procs {
			if !in[p.pid] && in[p.ppid] {
				in[p.pid] = true
				added = true
			}
		}
	}
	var main *rcProcess
	for i := range procs {
		p := &procs[i]
		if !in[p.pid] {
			continue
		}
		matched = append(matched, *p)
		if in[p.ppid] {
			continue
		}
		if main == nil || p.start.Before(main.start) || (p.start.Equal(main.start) && p.pid < main.pid) {
			main = p
		}
	}
	if main != nil {
		mainPID = main.pid
	}
	return matched, mainPID
}

// parseRcctlGet parses `rcctl get <service>` (service_class=daemon, service_flags=...).
func parseRcctlGet(service, out string) map[string]string {
	vars := make(map[string]string)
	prefix := service + "_"
	scanner := bufio.NewScanner(strings.NewReader(out))
	for scanner.Scan() {
		key, value, found := strings.Cut(scanner.Text(), "=")
		if !found || !strings.HasPrefix(key, prefix) {
			continue
		}
		vars[strings.TrimPrefix(key, prefix)] = value
	}
	return vars
}

// rcLogLine is a syslog line of a service, rewritten with an ISO 8601 timestamp.
type rcLogLine struct {
	time time.Time
	text string
}

// rcTagMatcher matches the syslog tags of a service: its names, and for privilege
// separated daemons the "<name>-<role>" tags of their processes (sshd-session).
func rcTagMatcher(names []string) func(tag string) bool {
	return func(tag string) bool {
		for _, n := range names {
			if tag == n || strings.HasPrefix(tag, n+"-") {
				return true
			}
		}
		return false
	}
}

// parseRcSyslog returns the lines of a syslogd(8) file whose tag matches
// ("Nov 25 14:37:01 host prog[123]: message"). Syslog omits the year, so
// timestamps more than a day in the future are taken from the previous year.
func parseRcSyslog(content string, match func(tag string) bool, now time.Time) []rcLogLine {
	var lines []rcLogLine
	scanner := bufio.NewScanner(strings.NewReader(content))
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		if len(line) < 16 {
			continue
		}
		f := strings.Fields(line[15:])
		if len(f) < 2 {
			continue
		}
		tag := f[1]
		if i := strings.IndexAny(tag, "[:"); i >= 0 {
			tag = tag[:i]
		}
		if !match(tag) {
			continue
		}
		t, err := time.ParseInLocation("Jan _2 15:04:05", line[:15], now.Location())
		if err != nil {
			continue
		}
		t = t.AddDate(now.Year(), 0, 0)
		if t.After(now.Add(24 * time.Hour)) {
			t = t.AddDate(-1, 0, 0)
		}
		lines = append(lines, rcLogLine{time: t, text: t.Format("2006-01-02T15:04:05-0700") + line[15:]})
	}
	return lines
}

// rcSyslogFile is a file written by syslogd(8) and the programs whose messages it may receive.
type rcSyslogFile struct {
	path     string
	programs []string // empty: all programs
	exclude  bool     // programs are the ones NOT logged (!-prog)
}

// accepts reports whether the file can hold messages from a matching program.
func (f rcSyslogFile) accepts(match func(tag string) bool) bool {
	if len(f.programs) == 0 {
		return true
	}
	return slices.ContainsFunc(f.programs, match) != f.exclude
}

// parseSyslogConf returns the files of syslog.conf(5) with the program block they
// belong to (!prog, !-prog, !*). Blocks for remote hosts (+host) are skipped.
func parseSyslogConf(content string) []rcSyslogFile {
	var files []rcSyslogFile
	var programs []string
	exclude, remote := false, false
	scanner := bufio.NewScanner(strings.NewReader(content))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || line[0] == '#' {
			continue
		}
		switch line[0] {
		case '!':
			spec := strings.TrimSpace(line[1:])
			exclude = strings.HasPrefix(spec, "-")
			spec = strings.TrimPrefix(spec, "-")
			programs = nil
			if spec != "*" {
				for p := range strings.SplitSeq(spec, ",") {
					if p = strings.TrimSpace(p); p != "" {
						programs = append(programs, p)
					}
				}
			}
			continue
		case '+', '-':
			host := strings.TrimSpace(line[1:])
			remote = host != "*" && host != "@"
			continue
		}
		f := strings.Fields(line)
		if remote || len(f) < 2 || !strings.HasPrefix(f[len(f)-1], "/") {
			continue
		}
		files = append(files, rcSyslogFile{path: f[len(f)-1], programs: programs, exclude: exclude})
	}
	return files
}

// rcOwnLogFiles returns the log files a daemon may write itself rather than through
// syslog, named after the service or one of its programs (/var/log/<n>.log or
// /var/log/<n>/<n>.log), as done by many packages.
func rcOwnLogFiles(names []string) []string {
	var files []string
	for _, n := range names {
		for _, v := range []string{n, strings.ReplaceAll(n, "_", "-")} {
			for _, f := range []string{"/var/log/" + v + ".log", "/var/log/" + v + "/" + v + ".log"} {
				if !slices.Contains(files, f) {
					files = append(files, f)
				}
			}
		}
	}
	return files
}

// rcLineTime finds the timestamp of a log line written by a daemon in its own file:
// logfmt time="RFC 3339", or a leading RFC 3339, "2006-01-02 15:04:05" or
// "2006/01/02 15:04:05" timestamp (optionally in brackets).
func rcLineTime(line string, loc *time.Location) (time.Time, bool) {
	if _, rest, found := strings.Cut(line, `time="`); found {
		if v, _, found := strings.Cut(rest, `"`); found {
			if t, err := time.Parse(time.RFC3339Nano, v); err == nil {
				return t, true
			}
		}
	}
	first := strings.Trim(firstField(line), "[]")
	if t, err := time.Parse(time.RFC3339Nano, first); err == nil {
		return t, true
	}
	if len(line) >= 20 {
		v := strings.TrimPrefix(line, "[")
		if len(v) >= 19 {
			for _, layout := range []string{"2006-01-02 15:04:05", "2006/01/02 15:04:05"} {
				if t, err := time.ParseInLocation(layout, v[:19], loc); err == nil {
					return t, true
				}
			}
		}
	}
	return time.Time{}, false
}

// parsePlainLog returns the lines of a daemon's own log file. Lines without a
// timestamp (continuations) take the one of the previous line, and fallback when
// no line has one, so the order of the file is kept when merging with syslog.
func parsePlainLog(content string, fallback time.Time) []rcLogLine {
	var lines []rcLogLine
	first := -1
	var last time.Time
	scanner := bufio.NewScanner(strings.NewReader(content))
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		text := scanner.Text()
		if strings.TrimSpace(text) == "" {
			continue
		}
		if t, ok := rcLineTime(text, fallback.Location()); ok {
			last = t
			if first < 0 {
				first = len(lines)
			}
		}
		lines = append(lines, rcLogLine{time: last, text: text})
	}
	if first < 0 {
		first = len(lines)
	}
	for i := range lines[:first] {
		if first < len(lines) {
			lines[i].time = lines[first].time
		} else {
			lines[i].time = fallback
		}
	}
	return lines
}
