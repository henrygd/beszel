//go:build testing

package agent

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Output of `ps -axww -o pid=,ppid=,rss=,cputime=,comm=,lstart=,command=` on OpenBSD 7.8.
const rcPsOutput = `    1     0   604    0:00.02 init         Sun Nov 23 14:56:20 2026 /sbin/init
36980     1  1468    0:00.02 smtpd        Sun Nov 23 14:56:46 2026 /usr/sbin/smtpd
42508 36980  1752    0:00.03 smtpd        Sun Nov 23 14:56:46 2026 smtpd: crypto (smtpd-ca)
57169 36980  2320    0:00.13 smtpd        Sun Nov 23 14:56:46 2026 smtpd: dispatcher (smtpd-dispatcher)
12635     1 13312   13:00.96 haproxy      Sun Nov 23 14:56:43 2026 /usr/local/sbin/haproxy -f /etc/haproxy/haproxy.cfg -D
18271     1  8668    2:59.33 beszel-agent Sun Nov 23 14:56:42 2026 /usr/local/bin/beszel-agent
64350  1149 55296    6:01.38 crowdsec     Sun Nov 23 14:58:13 2026 /usr/local/bin/crowdsec -c /etc/crowdsec/config.yaml
 1149 97603   804    0:00.02 sh           Sun Nov 23 14:58:13 2026 sh -c set -o monitor; /usr/local/bin/crowdsec -c /etc/crowdsec/config.yaml
23999     1  1100    0:00.09 qemu-ga      Sun Nov  9 14:56:37 2026 /usr/local/bin/qemu-ga -d -t /var/run/qemu-ga
 4242     1  9000 1-02:03:04 python3.12   Sun Nov 23 15:00:00 2026 /usr/local/bin/python3.12 /usr/local/bin/fail2ban-server -xf start
`

func TestParseRcProcesses(t *testing.T) {
	procs := parseRcProcesses(rcPsOutput, time.UTC)
	require.Len(t, procs, 10)
	haproxy := procs[4]
	assert.Equal(t, 12635, haproxy.pid)
	assert.Equal(t, 1, haproxy.ppid)
	assert.Equal(t, uint64(13312), haproxy.rssKB)
	assert.Equal(t, 13*time.Minute+960*time.Millisecond, haproxy.cpu)
	assert.Equal(t, "haproxy", haproxy.comm)
	assert.Equal(t, time.Date(2026, 11, 23, 14, 56, 43, 0, time.UTC), haproxy.start)
	assert.Equal(t, []string{"/usr/local/sbin/haproxy", "-f", "/etc/haproxy/haproxy.cfg", "-D"}, haproxy.args)
	assert.Equal(t, time.Date(2026, 11, 9, 14, 56, 37, 0, time.UTC), procs[8].start, "single digit day")
}

func TestParseCPUTime(t *testing.T) {
	for in, want := range map[string]time.Duration{
		"0:00.02":    20 * time.Millisecond,
		"13:00.96":   13*time.Minute + 960*time.Millisecond,
		"01:02:03":   time.Hour + 2*time.Minute + 3*time.Second,
		"1-02:03:04": 26*time.Hour + 3*time.Minute + 4*time.Second,
	} {
		got, ok := parseCPUTime(in)
		assert.True(t, ok, in)
		assert.InDelta(t, want, got, float64(time.Millisecond), in)
	}
	for _, in := range []string{"", "12", "a:b", "1:2:3:4"} {
		_, ok := parseCPUTime(in)
		assert.False(t, ok, in)
	}
}

func TestParseRcScript(t *testing.T) {
	s := parseRcScript("/etc/rc.d/beszel_agent", `#!/bin/ksh

daemon="/usr/local/bin/beszel-agent-run"
daemon_user="_beszel"

. /etc/rc.d/rc.subr

pexp="/usr/local/bin/beszel-agent"
rc_bg=YES
rc_reqs=network
rc_cmd $1
`)
	assert.Equal(t, "/usr/local/bin/beszel-agent-run", s.daemon)
	assert.Equal(t, "/usr/local/bin/beszel-agent", s.pexp)
	assert.Equal(t, []string{"network"}, s.reqs)
	assert.Equal(t, []string{"/usr/local/bin/beszel-agent-run", "/usr/local/bin/beszel-agent"}, s.programs())

	s = parseRcScript("/etc/rc.d/fail2ban", "daemon=\"/usr/local/bin/fail2ban-client\"\npexp=\"${daemon} -x start\"\n")
	assert.Equal(t, "${daemon} -x start", s.pexp)
	assert.Equal(t, "^(?:/usr/local/bin/fail2ban-client -x start)$", s.processPattern("").String())
	assert.Equal(t, []string{"/usr/local/bin/fail2ban-client"}, s.programs())
}

func TestMatchRcProcesses(t *testing.T) {
	procs := parseRcProcesses(rcPsOutput, time.UTC)

	matched, main := matchRcProcesses(procs, rcScript{daemon: "/usr/sbin/smtpd"}, "")
	assert.Len(t, matched, 3, "privilege separated children share the name")
	assert.Equal(t, 36980, main)

	matched, main = matchRcProcesses(procs, rcScript{daemon: "/usr/local/bin/beszel-agent-run", pexp: "/usr/local/bin/beszel-agent"}, "")
	require.Len(t, matched, 1, "wrapper exec'd into the agent")
	assert.Equal(t, 18271, main)

	matched, main = matchRcProcesses(procs, rcScript{daemon: "/usr/local/bin/fail2ban-server"}, "")
	require.Len(t, matched, 1, "program run by an interpreter")
	assert.Equal(t, 4242, main)

	matched, _ = matchRcProcesses(procs, rcScript{daemon: "/usr/sbin/ntpd"}, "")
	assert.Empty(t, matched)
	matched, _ = matchRcProcesses(procs, rcScript{}, "")
	assert.Empty(t, matched)
}

func TestParseRcctlGet(t *testing.T) {
	vars := parseRcctlGet("haproxy", "haproxy_class=daemon\nhaproxy_flags=-f /etc/haproxy/haproxy.cfg\nhaproxy_logger=\nhaproxy_rtable=0\nhaproxy_timeout=30\nhaproxy_user=root\n")
	assert.Equal(t, "daemon", vars["class"])
	assert.Equal(t, "-f /etc/haproxy/haproxy.cfg", vars["flags"])
	assert.Equal(t, "root", vars["user"])
	assert.Equal(t, "", vars["logger"])
}

func TestParseRcSyslog(t *testing.T) {
	loc := time.FixedZone("CET", 3600)
	now := time.Date(2026, 1, 2, 10, 0, 0, 0, loc)
	logs := `Dec 31 23:59:58 srv-haproxy haproxy[12635]: Proxy http started.
Jan  2 09:00:00 srv-haproxy ntpd[35574]: adjusting local clock by -0.012s
Jan  2 09:30:01 srv-haproxy haproxy: backend down
short line
`
	lines := parseRcSyslog(logs, rcTagMatcher([]string{"haproxy"}), now)
	require.Len(t, lines, 2)
	assert.Equal(t, "2025-12-31T23:59:58+0100 srv-haproxy haproxy[12635]: Proxy http started.", lines[0].text, "previous year")
	assert.Equal(t, "2026-01-02T09:30:01+0100 srv-haproxy haproxy: backend down", lines[1].text)
}

func TestParseRcScriptPseudoService(t *testing.T) {
	s := parseRcScript("/etc/rc.d/waf_crowdsec", `#!/bin/ksh
# pseudo service: up while HAProxy reaches the WAF agent
daemon="/usr/bin/true"
. /etc/rc.d/rc.subr
rc_reload=NO
rc_check() { true; }
rc_cmd $1
`)
	assert.Equal(t, "pseudo service: up while HAProxy reaches the WAF agent", s.description)
	assert.True(t, s.noReload)
	assert.False(t, s.noStop)
	assert.Empty(t, s.programs(), "no process to look for")

	s = parseRcScript("/etc/rc.d/ntpd", "#!/bin/ksh\n#\n# $OpenBSD: ntpd,v 1.4 2018/01/11 19:52:12 rpe Exp $\n\ndaemon=\"/usr/sbin/ntpd\"\n")
	assert.Empty(t, s.description)
	assert.Equal(t, []string{"/usr/sbin/ntpd"}, s.programs())
}

// Processes of an OpenBSD 8.0 host (ps with rcPsArgs).
const rcPsOutput80 = `  755     1   900    0:00.10 syslogd-parent Thu Nov 26 09:00:00 2026 syslogd-parent: [priv] (syslogd-parent)
26880   755  1200    0:01.00 syslogd      Thu Nov 26 09:00:00 2026 /usr/sbin/syslogd -a /var/haproxy/dev/log
31026     1  1500    0:00.20 sshd         Thu Nov 26 09:00:01 2026 sshd: /usr/sbin/sshd [listener] 0 of 10-100 startups (sshd)
 6715 31026  2000    0:00.05 sshd-session Thu Nov 26 22:00:00 2026 sshd-session: root [postauth] (sshd-session)
21774     1 30000   10:00.00 haproxy      Thu Nov 26 09:00:02 2026 /usr/local/sbin/haproxy -f /etc/haproxy/haproxy.cfg
41214     1  1100    0:00.09 qemu-ga      Thu Nov 26 09:00:02 2026 /usr/local/bin/qemu-ga -d -t /var/run/qemu-ga -f /var/run/qemu-ga/qemu-ga.pid
59407     1 60000    5:00.00 crowdsec     Thu Nov 26 09:01:00 2026 /usr/local/bin/crowdsec
86975     1   800    0:00.01 ntpd         Thu Nov 26 09:00:00 2026 /usr/sbin/ntpd
71179 86975   900    0:00.30 ntpd         Thu Nov 26 09:00:00 2026 ntpd: ntp engine (ntpd)
`

func TestProcessPattern(t *testing.T) {
	procs := parseRcProcesses(rcPsOutput80, time.UTC)
	for _, tc := range []struct {
		script, flags string
		pids          []int
		main          int
	}{
		{"daemon=\"/usr/local/sbin/haproxy\"\ndaemon_flags=\"-f /etc/haproxy/haproxy.cfg\"\npexp=\"${daemon}${daemon_flags:+ ${daemon_flags}}.*\"\n", "-f /etc/haproxy/haproxy.cfg", []int{21774}, 21774},
		{"daemon=\"/usr/sbin/sshd\"\npexp=\"sshd: ${daemon}${daemon_flags:+ ${daemon_flags}} \\[listener\\].*\"\n", "", []int{31026, 6715}, 31026},
		{"daemon=\"/usr/sbin/syslogd\"\npexp=\"syslogd-parent: \\[priv\\]\"\n", "-a /var/haproxy/dev/log", []int{755, 26880}, 755},
		{"daemon=\"/usr/local/bin/qemu-ga -d\"\n", "-t /var/run/qemu-ga -f /var/run/qemu-ga/qemu-ga.pid", []int{41214}, 41214},
		{"daemon=\"/usr/sbin/ntpd\"\n", "", []int{86975, 71179}, 86975},
		{"daemon=\"/usr/bin/true\"\npexp=\"/usr/local/bin/crowdsec\"\nrc_check() { /usr/sbin/rcctl check crowdsec; }\n", "", []int{59407}, 59407},
		{"daemon=\"/usr/bin/true\"\nrc_check() { [ -d /var/run/haproxy ]; }\n", "", nil, 0},
	} {
		s := parseRcScript("/etc/rc.d/x", tc.script)
		matched, main := matchRcProcesses(procs, s, tc.flags)
		var pids []int
		for _, p := range matched {
			pids = append(pids, p.pid)
		}
		assert.ElementsMatch(t, tc.pids, pids, tc.script)
		assert.Equal(t, tc.main, main, tc.script)
	}
	assert.Equal(t, []string{"/usr/local/bin/qemu-ga"}, parseRcScript("", "daemon=\"/usr/local/bin/qemu-ga -d\"\n").programs(), "daemon with arguments")
	assert.Nil(t, rcScript{daemon: "/usr/sbin/x", pexp: "${unknown}"}.processPattern(""))
}

func TestExpandRcVars(t *testing.T) {
	vars := map[string]string{"daemon": "/usr/sbin/sshd", "daemon_flags": ""}
	got, ok := expandRcVars("sshd: ${daemon}${daemon_flags:+ ${daemon_flags}} x", vars)
	assert.True(t, ok)
	assert.Equal(t, "sshd: /usr/sbin/sshd x", got)
	vars["daemon_flags"] = "-4"
	got, _ = expandRcVars("$daemon${daemon_flags:+ ${daemon_flags}}", vars)
	assert.Equal(t, "/usr/sbin/sshd -4", got)
	_, ok = expandRcVars("${other}", vars)
	assert.False(t, ok)
}

func TestParseSyslogConf(t *testing.T) {
	files := parseSyslogConf(`*.notice;auth,authpriv,cron,ftp,kern,lpr,mail,user.none	/var/log/messages
auth.info						/var/log/authlog
daemon.info						/var/log/daemon
*.err							root
*.emerg							*
#*.*							@loghost
local0.*        /var/log/haproxy.log
!haproxy
*.*						/var/log/haproxy
!*
!-ntpd,smtpd
*.*	/var/log/others
!*
+loghost
*.*	/var/log/remote
+*
mail.info	|/usr/local/bin/filter
`)
	var paths []string
	for _, f := range files {
		paths = append(paths, f.path)
	}
	assert.Equal(t, []string{"/var/log/messages", "/var/log/authlog", "/var/log/daemon", "/var/log/haproxy.log", "/var/log/haproxy", "/var/log/others"}, paths)
	haproxy, ntpd := rcTagMatcher([]string{"haproxy"}), rcTagMatcher([]string{"ntpd"})
	assert.True(t, files[0].accepts(ntpd))
	assert.True(t, files[4].accepts(haproxy))
	assert.False(t, files[4].accepts(ntpd))
	assert.True(t, files[5].accepts(haproxy))
	assert.False(t, files[5].accepts(ntpd))
}

func TestRcTagMatcher(t *testing.T) {
	match := rcTagMatcher([]string{"sshd", "waf_crowdsec"})
	assert.True(t, match("sshd"))
	assert.True(t, match("sshd-session"))
	assert.True(t, match("waf_crowdsec"))
	assert.False(t, match("sshdx"))
	assert.False(t, match("smtpd"))
}

func TestRcOwnLogFiles(t *testing.T) {
	files := rcOwnLogFiles([]string{"crowdsec_firewall_bouncer", "crowdsec"})
	assert.Contains(t, files, "/var/log/crowdsec-firewall-bouncer.log")
	assert.Contains(t, files, "/var/log/crowdsec-firewall-bouncer/crowdsec-firewall-bouncer.log")
	assert.Contains(t, files, "/var/log/crowdsec/crowdsec.log")
	assert.Len(t, files, 6)
}

func TestParsePlainLog(t *testing.T) {
	fallback := time.Date(2026, 11, 26, 23, 0, 0, 0, time.UTC)
	lines := parsePlainLog(`panic: something
time="2026-11-26T22:10:01+01:00" level=info msg="Starting processing data"
  continuation
2026/11/26 22:11:00 other format

`, fallback)
	require.Len(t, lines, 4)
	start := time.Date(2026, 11, 26, 21, 10, 1, 0, time.UTC)
	assert.True(t, lines[0].time.Equal(start), "leading line takes the first timestamp")
	assert.True(t, lines[1].time.Equal(start))
	assert.True(t, lines[2].time.Equal(start), "continuation")
	assert.Equal(t, time.Date(2026, 11, 26, 22, 11, 0, 0, time.UTC), lines[3].time)
	assert.Equal(t, "  continuation", lines[2].text)

	lines = parsePlainLog("no time here\nnor here\n", fallback)
	require.Len(t, lines, 2)
	assert.Equal(t, fallback, lines[1].time)
}
