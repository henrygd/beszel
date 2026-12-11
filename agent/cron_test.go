//go:build testing && linux

package agent

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/fxamacker/cbor/v2"
	"github.com/henrygd/beszel/internal/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

// writeCronFile writes content at root+rel, creating its directory.
func writeCronFile(t *testing.T, root, rel, content string) string {
	t.Helper()
	path := filepath.Join(root, rel)
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
	return path
}

// readCronJobsQuickly fails the test instead of hanging when a read blocks,
// and checks that no source is both read and unreadable.
func readCronJobsQuickly(t *testing.T, root string) common.CronAnswer {
	t.Helper()
	done := make(chan common.CronAnswer, 1)
	go func() { done <- readCronJobs(root) }()
	select {
	case answer := <-done:
		assertCronConsistent(t, answer)
		return answer
	case <-time.After(10 * time.Second):
		t.Fatal("readCronJobs did not return")
		return common.CronAnswer{}
	}
}

func assertCronConsistent(t *testing.T, answer common.CronAnswer) {
	t.Helper()
	unreadable := map[string]bool{}
	for _, source := range answer.Unreadable {
		assert.False(t, unreadable[source], "listed twice: %s", source)
		unreadable[source] = true
	}
	for _, e := range answer.Entries {
		assert.False(t, unreadable[e.Source], "both read and unreadable: %s", e.Source)
		if e.Line == 0 {
			assert.False(t, unreadable[e.Command], "both listed and unreadable: %s", e.Command)
		}
	}
}

// bothResolvers runs a test with openat2 and with the component-by-component
// fallback used on kernels without it.
func bothResolvers(t *testing.T, test func(t *testing.T)) {
	t.Run("openat2", test)
	t.Run("fallback", func(t *testing.T) {
		cronForceFallback = true
		t.Cleanup(func() { cronForceFallback = false })
		test(t)
	})
}

func TestCronSystemAndUserFiles(t *testing.T) {
	root := t.TempDir()
	writeCronFile(t, root, "etc/crontab", strings.Join([]string{
		"# plain comment, skipped",
		"",
		"SHELL=/bin/sh",
		"PATH = \"/usr/bin:/bin\"",
		"17 *\t* * *  root  cd / && run-parts --report /etc/cron.hourly",
		"#25 6 * * mon-fri root /usr/local/bin/backup --full",
		"# run the backup every day at noon please",
		"not a job line",
	}, "\n"))
	writeCronFile(t, root, "etc/cron.d/zeta", "@daily alice /opt/tool/clean.sh   --old\n")
	writeCronFile(t, root, "etc/cron.d/alpha", "*/5 * * * * bob echo hello\n")
	writeCronFile(t, root, "var/spool/cron/crontabs/carol", "MAILTO=carol\n0 3 * * 1 /home/carol/report.sh\n# @reboot /home/carol/start.sh\n")
	writeCronFile(t, root, "var/spool/cron/dave", "@hourly /usr/bin/true\n")
	writeCronFile(t, root, "etc/crontabs/erin", "0~30 * * * * /usr/bin/erin-task\n")
	writeCronFile(t, root, "etc/debian_version", "13.0\n") // Debian run-parts name rule
	daily := writeCronFile(t, root, "etc/cron.daily/logrotate", "#!/bin/sh\nsecret content never read\n")
	require.NoError(t, os.Chmod(daily, 0o755))
	writeCronFile(t, root, "etc/cron.daily/not-executable", "")
	notRunParts := writeCronFile(t, root, "etc/cron.daily/tool.sh", "")
	require.NoError(t, os.Chmod(notRunParts, 0o755))
	writeCronFile(t, root, "etc/cron.daily/.placeholder", "")
	require.NoError(t, os.Mkdir(filepath.Join(root, "etc/cron.daily/subdir"), 0o755))
	weekly := writeCronFile(t, root, "etc/cron.weekly/report", "")
	require.NoError(t, os.Chmod(weekly, 0o700))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "etc/cron.hourly"), 0o755))

	answer := readCronJobsQuickly(t, root)
	assert.False(t, answer.Truncated)
	assert.Empty(t, answer.Unreadable)
	assert.NotNil(t, answer.Unreadable)
	assert.Equal(t, []common.CronEntry{
		{Source: "/etc/crontab", Command: "SHELL=/bin/sh", Line: 3, Env: true},
		{Source: "/etc/crontab", Command: "PATH=\"/usr/bin:/bin\"", Line: 4, Env: true},
		{Source: "/etc/crontab", User: "root", Schedule: "17 * * * *", Command: "cd / && run-parts --report /etc/cron.hourly", Line: 5},
		{Source: "/etc/crontab", User: "root", Schedule: "25 6 * * mon-fri", Command: "/usr/local/bin/backup --full", Line: 6, Disabled: true},
		{Source: "/etc/cron.d/alpha", User: "bob", Schedule: "*/5 * * * *", Command: "echo hello", Line: 1},
		{Source: "/etc/cron.d/zeta", User: "alice", Schedule: "@daily", Command: "/opt/tool/clean.sh   --old", Line: 1},
		{Source: "/var/spool/cron/crontabs/carol", User: "carol", Command: "MAILTO=carol", Line: 1, Env: true},
		{Source: "/var/spool/cron/crontabs/carol", User: "carol", Schedule: "0 3 * * 1", Command: "/home/carol/report.sh", Line: 2},
		{Source: "/var/spool/cron/crontabs/carol", User: "carol", Schedule: "@reboot", Command: "/home/carol/start.sh", Line: 3, Disabled: true},
		{Source: "/var/spool/cron/dave", User: "dave", Schedule: "@hourly", Command: "/usr/bin/true", Line: 1},
		{Source: "/etc/crontabs/erin", User: "erin", Schedule: "0~30 * * * *", Command: "/usr/bin/erin-task", Line: 1},
		{Source: "/etc/cron.daily", User: "root", Schedule: "@daily", Command: "/etc/cron.daily/logrotate"},
		{Source: "/etc/cron.daily", User: "root", Schedule: "@daily", Command: "/etc/cron.daily/not-executable", Disabled: true},
		{Source: "/etc/cron.daily", User: "root", Schedule: "@daily", Command: "/etc/cron.daily/tool.sh", Disabled: true},
		{Source: "/etc/cron.weekly", User: "root", Schedule: "@weekly", Command: "/etc/cron.weekly/report"},
	}, answer.Entries)
}

func TestCronRunPartsScriptsAreNeverOpened(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permissions are not enforced for root")
	}
	root := t.TempDir()
	locked := writeCronFile(t, root, "etc/cron.monthly/locked", "")
	require.NoError(t, os.Chmod(locked, 0o100)) // executable, not readable
	require.NoError(t, syscall.Mkfifo(filepath.Join(root, "etc/cron.monthly/fifo"), 0o755))
	answer := readCronJobsQuickly(t, root)
	assert.Empty(t, answer.Unreadable)
	assert.Equal(t, []common.CronEntry{
		{Source: "/etc/cron.monthly", User: "root", Schedule: "@monthly", Command: "/etc/cron.monthly/locked"},
	}, answer.Entries)
}

func TestCronDisabledLineCheck(t *testing.T) {
	root := t.TempDir()
	writeCronFile(t, root, "etc/crontab", strings.Join([]string{
		"# 10 20 items are kept here",
		"# --- --- --- --- --- foo",
		"# 1 2 3 jan mon",
		"#5 4 * jan,feb sun-sat root /bin/named",
		"5 4 x * * root /bin/letter-in-day-of-month",
		"0~30 * * * * root /bin/random",
		"#*/15 1~5 * * * root /bin/disabled-random",
	}, "\n"))
	answer := readCronJobsQuickly(t, root)
	assert.Equal(t, []common.CronEntry{
		{Source: "/etc/crontab", User: "root", Schedule: "5 4 * jan,feb sun-sat", Command: "/bin/named", Line: 4, Disabled: true},
		{Source: "/etc/crontab", User: "root", Schedule: "0~30 * * * *", Command: "/bin/random", Line: 6},
		{Source: "/etc/crontab", User: "root", Schedule: "*/15 1~5 * * *", Command: "/bin/disabled-random", Line: 7, Disabled: true},
	}, answer.Entries)
}

func TestCronHiddenEnvValues(t *testing.T) {
	root := t.TempDir()
	writeCronFile(t, root, "etc/crontab", strings.Join([]string{
		"API_KEY=abc123",
		"github_token = ghp_example",
		"ClientSecret=s3cr3t",
		"DB_PASSWORD=\"hunter2\"",
		"DB_PASS=pw1",
		"SMTP_PASS=pw2",
		"SMTP_PASSWD=pw3",
		"BASIC_AUTH=pw4",
		"PRIVATE_PEM=pw5",
		"SENTRY_DSN=https://pw6.example.invalid/1",
		"AWS_CREDENTIALS_FILE=/x/y",
		"DATABASE_URL=postgres://u:pw7@h/db",
		"MIRROR=https://anonymous@mirror.example.invalid/",
		"\"TOKEN\"=pw8",
		"'Name With Space'=visible",
		"export API_KEY=pw9",
		"#API_KEY=pw10",
		"# API_KEY = pw11",
		"HOME=/root",
	}, "\n"))
	answer := readCronJobsQuickly(t, root)
	var commands []string
	for _, e := range answer.Entries {
		assert.True(t, e.Env)
		assert.Empty(t, e.Schedule)
		commands = append(commands, e.Command)
	}
	assert.Equal(t, []string{
		"API_KEY=<hidden>",
		"github_token=<hidden>",
		"ClientSecret=<hidden>",
		"DB_PASSWORD=<hidden>",
		"DB_PASS=<hidden>",
		"SMTP_PASS=<hidden>",
		"SMTP_PASSWD=<hidden>",
		"BASIC_AUTH=<hidden>",
		"PRIVATE_PEM=<hidden>",
		"SENTRY_DSN=<hidden>",
		"AWS_CREDENTIALS_FILE=<hidden>",
		"DATABASE_URL=<hidden>",
		"MIRROR=https://anonymous@mirror.example.invalid/",
		"\"TOKEN\"=<hidden>",
		"'Name With Space'=visible",
		"HOME=/root",
	}, commands)
	data, err := cbor.Marshal(answer)
	require.NoError(t, err)
	for i := 1; i <= 11; i++ {
		assert.NotContains(t, string(data), fmt.Sprintf("pw%d", i))
	}
}

func TestCronSkipsNamesCronSkips(t *testing.T) {
	root := t.TempDir()
	writeCronFile(t, root, "etc/cron.d/job", "@daily root /bin/a\n")
	writeCronFile(t, root, "etc/cron.d/job.dpkg-old", "@daily root /bin/b\n")
	writeCronFile(t, root, "etc/cron.d/job~", "@daily root /bin/c\n")
	writeCronFile(t, root, "etc/cron.d/.placeholder", "@daily root /bin/d\n")
	writeCronFile(t, root, "var/spool/cron/crontabs/first.last", "@daily /bin/e\n")
	writeCronFile(t, root, "var/spool/cron/crontabs/.hidden", "@daily /bin/f\n")
	writeCronFile(t, root, "var/spool/cron/crontabs/erin~", "@daily /bin/g\n")
	answer := readCronJobsQuickly(t, root)
	require.Len(t, answer.Entries, 2)
	assert.Equal(t, "/bin/a", answer.Entries[0].Command)
	assert.Equal(t, "first.last", answer.Entries[1].User)
}

func TestCronMissingAndUnreadableSources(t *testing.T) {
	root := t.TempDir()
	answer := readCronJobsQuickly(t, root)
	assert.Empty(t, answer.Entries)
	assert.Empty(t, answer.Unreadable, "missing sources are not listed")
	assert.False(t, cronAvailable(root))

	if os.Geteuid() == 0 {
		t.Skip("permissions are not enforced for root")
	}
	writeCronFile(t, root, "etc/crontab", "@daily root /bin/a\n")
	locked := writeCronFile(t, root, "etc/cron.d/locked", "@daily root /bin/b\n")
	require.NoError(t, os.Chmod(locked, 0))
	spool := filepath.Join(root, "var/spool/cron/crontabs")
	writeCronFile(t, root, "var/spool/cron/crontabs/frank", "@daily /bin/c\n")
	require.NoError(t, os.Chmod(spool, 0))
	t.Cleanup(func() { _ = os.Chmod(spool, 0o755) })

	answer = readCronJobsQuickly(t, root)
	require.Len(t, answer.Entries, 1)
	assert.Equal(t, "/etc/crontab", answer.Entries[0].Source)
	assert.Equal(t, []string{"/etc/cron.d/locked", "/var/spool/cron/crontabs"}, answer.Unreadable)
	assert.True(t, cronAvailable(root))

	require.NoError(t, os.Chmod(filepath.Join(root, "etc/crontab"), 0))
	assert.False(t, cronAvailable(root), "nothing readable left")
}

// cronOutside makes a directory outside root holding crontabs whose content
// must never reach an answer.
func cronOutside(t *testing.T) string {
	t.Helper()
	outside := t.TempDir()
	leak := "@daily root /bin/leaked\n@daily /bin/leaked\nsecret:line\n"
	for _, rel := range []string{"crontab", "shadow", "cron.d/job", "cron/crontabs/gina", "cron/gina", "spool/cron/crontabs/gina"} {
		writeCronFile(t, outside, rel, leak)
	}
	return outside
}

func assertNoLeak(t *testing.T, answer common.CronAnswer) {
	t.Helper()
	data, err := cbor.Marshal(answer)
	require.NoError(t, err)
	assert.NotContains(t, string(data), "leaked")
	assert.NotContains(t, string(data), "secret")
}

func TestCronSymlinks(t *testing.T) {
	bothResolvers(t, func(t *testing.T) {
		t.Run("symlinked etc", func(t *testing.T) {
			root, outside := t.TempDir(), cronOutside(t)
			require.NoError(t, os.Symlink(outside, filepath.Join(root, "etc")))
			answer := readCronJobsQuickly(t, root)
			assert.Empty(t, answer.Entries)
			assert.Equal(t, []string{"/etc/crontab", "/etc/cron.d", "/etc/crontabs",
				"/etc/cron.hourly", "/etc/cron.daily", "/etc/cron.weekly", "/etc/cron.monthly"}, answer.Unreadable)
			assertNoLeak(t, answer)
			assert.False(t, cronAvailable(root))
		})

		t.Run("symlinked cron.d", func(t *testing.T) {
			root, outside := t.TempDir(), cronOutside(t)
			writeCronFile(t, root, "etc/crontab", "@daily root /bin/real\n")
			require.NoError(t, os.Symlink(filepath.Join(outside, "cron.d"), filepath.Join(root, "etc/cron.d")))
			answer := readCronJobsQuickly(t, root)
			require.Len(t, answer.Entries, 1)
			assert.Equal(t, "/bin/real", answer.Entries[0].Command)
			assert.Equal(t, []string{"/etc/cron.d"}, answer.Unreadable)
			assertNoLeak(t, answer)
		})

		t.Run("symlinked var/spool/cron", func(t *testing.T) {
			root, outside := t.TempDir(), cronOutside(t)
			require.NoError(t, os.MkdirAll(filepath.Join(root, "var/spool"), 0o755))
			require.NoError(t, os.Symlink(filepath.Join(outside, "cron"), filepath.Join(root, "var/spool/cron")))
			answer := readCronJobsQuickly(t, root)
			assert.Empty(t, answer.Entries)
			assert.Equal(t, []string{"/var/spool/cron/crontabs", "/var/spool/cron"}, answer.Unreadable)
			assertNoLeak(t, answer)
		})

		t.Run("symlinked var", func(t *testing.T) {
			root, outside := t.TempDir(), cronOutside(t)
			require.NoError(t, os.Symlink(outside, filepath.Join(root, "var")))
			answer := readCronJobsQuickly(t, root)
			assert.Empty(t, answer.Entries)
			assert.Equal(t, []string{"/var/spool/cron/crontabs", "/var/spool/cron"}, answer.Unreadable)
			assertNoLeak(t, answer)
		})

		t.Run("symlinked /etc/crontab and entries", func(t *testing.T) {
			root, outside := t.TempDir(), cronOutside(t)
			require.NoError(t, os.MkdirAll(filepath.Join(root, "etc/cron.d"), 0o755))
			require.NoError(t, os.Symlink(filepath.Join(outside, "crontab"), filepath.Join(root, "etc/crontab")))
			require.NoError(t, os.Symlink(filepath.Join(outside, "shadow"), filepath.Join(root, "etc/cron.d/link")))
			require.NoError(t, os.Symlink("/etc/passwd", filepath.Join(root, "etc/cron.d/absolute")))
			require.NoError(t, os.Symlink("../crontab", filepath.Join(root, "etc/cron.d/relative")))
			writeCronFile(t, root, "etc/cron.d/real", "@daily root /bin/real\n")
			require.NoError(t, os.MkdirAll(filepath.Join(root, "var/spool/cron/crontabs"), 0o755))
			require.NoError(t, os.Symlink(filepath.Join(outside, "cron/gina"), filepath.Join(root, "var/spool/cron/crontabs/gina")))
			require.NoError(t, os.MkdirAll(filepath.Join(root, "etc/cron.daily"), 0o755))
			require.NoError(t, os.Symlink("/bin/sh", filepath.Join(root, "etc/cron.daily/shell")))

			answer := readCronJobsQuickly(t, root)
			require.Len(t, answer.Entries, 2)
			assert.Equal(t, "/bin/real", answer.Entries[0].Command)
			assert.Equal(t, common.CronEntry{Source: "/etc/cron.daily", User: "root", Schedule: "@daily",
				Command: "/etc/cron.daily/shell"}, answer.Entries[1], "a run-parts symlink is listed by name, never followed")
			assert.Equal(t, []string{"/etc/crontab", "/etc/cron.d/absolute", "/etc/cron.d/link", "/etc/cron.d/relative",
				"/var/spool/cron/crontabs/gina"}, answer.Unreadable)
			assertNoLeak(t, answer)
		})

		t.Run("absolute symlink under HOST_ROOT pointing outside", func(t *testing.T) {
			root, outside := t.TempDir(), cronOutside(t)
			// Inside a container an absolute link would resolve against the
			// container's own filesystem; it must not be followed at all.
			require.NoError(t, os.MkdirAll(filepath.Join(root, "var"), 0o755))
			require.NoError(t, os.Symlink(filepath.Join(outside, "spool"), filepath.Join(root, "var/spool")))
			require.NoError(t, os.MkdirAll(filepath.Join(root, "etc"), 0o755))
			require.NoError(t, os.Symlink(filepath.Join(outside, "cron.d"), filepath.Join(root, "etc/cron.d")))
			answer := readCronJobsQuickly(t, root)
			assert.Empty(t, answer.Entries)
			assert.Equal(t, []string{"/etc/cron.d", "/var/spool/cron/crontabs", "/var/spool/cron"}, answer.Unreadable)
			assertNoLeak(t, answer)
		})
	})
}

func TestCronSpecialFilesSkipped(t *testing.T) {
	bothResolvers(t, func(t *testing.T) {
		root := t.TempDir()
		require.NoError(t, os.MkdirAll(filepath.Join(root, "etc/cron.d"), 0o755))
		require.NoError(t, syscall.Mkfifo(filepath.Join(root, "etc/cron.d/fifo"), 0o644))
		writeCronFile(t, root, "etc/cron.d/dirjob/inner", "@daily root /bin/inner\n")
		writeCronFile(t, root, "etc/cron.d/real", "@daily root /bin/real\n")
		writeCronFile(t, root, "var/spool/cron/crontabs/frank", "@daily /bin/frank\n")
		answer := readCronJobsQuickly(t, root)
		require.Len(t, answer.Entries, 2, "the crontabs directory inside /var/spool/cron is skipped")
		assert.Equal(t, "/bin/real", answer.Entries[0].Command)
		assert.Equal(t, "/bin/frank", answer.Entries[1].Command)
		assert.Empty(t, answer.Unreadable)
	})

	t.Run("crontab that is not a regular file", func(t *testing.T) {
		root := t.TempDir()
		require.NoError(t, os.MkdirAll(filepath.Join(root, "etc/crontab"), 0o755))
		answer := readCronJobsQuickly(t, root)
		assert.Equal(t, []string{"/etc/crontab"}, answer.Unreadable)
	})
}

func TestCronResolverRefusesSymlinkAndFifo(t *testing.T) {
	bothResolvers(t, func(t *testing.T) {
		dir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(dir, "target"), []byte("x"), 0o644))
		require.NoError(t, os.Symlink("target", filepath.Join(dir, "link")))
		require.NoError(t, os.Mkdir(filepath.Join(dir, "sub"), 0o755))
		require.NoError(t, os.Symlink("sub", filepath.Join(dir, "sublink")))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "sub/file"), []byte("y"), 0o644))
		require.NoError(t, syscall.Mkfifo(filepath.Join(dir, "fifo"), 0o644))

		r, err := newCronResolver(dir)
		require.NoError(t, err)
		defer r.close()
		if cronForceFallback {
			assert.False(t, r.openat2)
		}

		_, err = r.open("link", cronFileFlags)
		assert.ErrorIs(t, err, unix.ELOOP)
		_, err = r.open("sublink/file", cronFileFlags)
		assert.Error(t, err)
		fd, err := r.open("sub/file", cronFileFlags)
		require.NoError(t, err)
		read, err := readCronFd(fd, "sub/file", true)
		require.NoError(t, err)
		assert.Equal(t, "y", string(read.data))

		fd, err = r.open("fifo", cronFileFlags)
		require.NoError(t, err, "a FIFO opens without blocking")
		_, err = readCronFd(fd, "fifo", true)
		assert.ErrorIs(t, err, errNotRegular)
		fd, err = r.open("sub", cronFileFlags)
		require.NoError(t, err)
		_, err = readCronFd(fd, "sub", true)
		assert.ErrorIs(t, err, errNotRegular)
	})
}

func TestCronNulAndLongLines(t *testing.T) {
	root := t.TempDir()
	long := strings.Repeat("a", 3<<20) // one 3 MiB line, beyond the 1 MiB read
	writeCronFile(t, root, "etc/cron.d/long", "@daily root /bin/"+long+"\n@daily root /bin/after\n")
	writeCronFile(t, root, "etc/cron.d/nul", "@daily root /bin/a\x00b\x01c\r\n\x00\x00\x00\n")

	answer := readCronJobsQuickly(t, root)
	assert.True(t, answer.Truncated)
	require.Len(t, answer.Entries, 2)
	assert.Len(t, []rune(answer.Entries[0].Command), cronMaxCommand)
	assert.True(t, strings.HasPrefix(answer.Entries[0].Command, "/bin/aaa"))
	assert.Equal(t, "/bin/abc", answer.Entries[1].Command, "control characters removed")
}

func TestCronInvalidUTF8(t *testing.T) {
	root := t.TempDir()
	writeCronFile(t, root, "etc/crontab", "@daily root /bin/\xff\xfe\n")
	answer := readCronJobsQuickly(t, root)
	require.Len(t, answer.Entries, 1)
	assert.Equal(t, "/bin/�", answer.Entries[0].Command)
}

func TestCronCaps(t *testing.T) {
	t.Run("entries", func(t *testing.T) {
		root := t.TempDir()
		var b strings.Builder
		for range 100000 {
			b.WriteString("* * * * * root /bin/true\n")
		}
		for _, name := range []string{"a", "b", "c", "d"} {
			writeCronFile(t, root, "etc/cron.d/"+name, b.String())
		}
		answer := readCronJobsQuickly(t, root)
		assert.True(t, answer.Truncated)
		assert.Len(t, answer.Entries, cronMaxEntries)
	})

	t.Run("per file", func(t *testing.T) {
		root := t.TempDir()
		writeCronFile(t, root, "var/spool/cron/crontabs/alice", strings.Repeat("@daily /bin/alice\n", 1000))
		writeCronFile(t, root, "var/spool/cron/crontabs/bob", "@daily /bin/bob\n")
		for i := range cronMaxPerFile + 20 {
			writeCronFile(t, root, fmt.Sprintf("etc/cron.daily/s%04d", i), "")
		}
		answer := readCronJobsQuickly(t, root)
		assert.True(t, answer.Truncated)
		require.Len(t, answer.Entries, 2*cronMaxPerFile+1)
		assert.Equal(t, "alice", answer.Entries[cronMaxPerFile-1].User)
		assert.Equal(t, "bob", answer.Entries[cronMaxPerFile].User, "one crontab cannot hide later sources")
		assert.Equal(t, "/etc/cron.daily", answer.Entries[2*cronMaxPerFile].Source)
	})

	t.Run("walk stops at the entries cap", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("permissions are not enforced for root")
		}
		root := t.TempDir()
		for _, name := range []string{"a", "b", "c", "d"} {
			writeCronFile(t, root, "etc/cron.d/"+name, strings.Repeat("@daily root /bin/true\n", cronMaxPerFile))
		}
		locked := writeCronFile(t, root, "etc/cron.d/locked", "")
		require.NoError(t, os.Chmod(locked, 0))
		writeCronFile(t, root, "etc/cron.daily/script", "")
		answer := readCronJobsQuickly(t, root)
		assert.True(t, answer.Truncated)
		assert.Len(t, answer.Entries, cronMaxEntries)
		assert.Empty(t, answer.Unreadable, "later sources are not visited")
	})

	t.Run("exactly at the caps is not truncated", func(t *testing.T) {
		root := t.TempDir()
		for _, name := range []string{"a", "b", "c"} {
			writeCronFile(t, root, "etc/cron.d/"+name, strings.Repeat("@daily root /bin/true\n", cronMaxPerFile))
		}
		answer := readCronJobsQuickly(t, root)
		assert.False(t, answer.Truncated)
		assert.Len(t, answer.Entries, cronMaxEntries)
	})

	t.Run("byte budget", func(t *testing.T) {
		root := t.TempDir()
		line := "@daily root " + strings.Repeat("€", cronMaxCommand) + "\n" // 3 bytes a character
		for _, name := range []string{"a", "b", "c"} {
			writeCronFile(t, root, "etc/cron.d/"+name, strings.Repeat(line, cronMaxPerFile))
		}
		answer := readCronJobsQuickly(t, root)
		assert.True(t, answer.Truncated)
		assert.Less(t, len(answer.Entries), cronMaxEntries)
		var encoded bytes.Buffer
		require.NoError(t, encodeSSHResponse(&encoded, answer, nil), "the SSH server's own encoding")
		assert.Less(t, encoded.Len(), 256<<10)
	})

	t.Run("fields", func(t *testing.T) {
		root := t.TempDir()
		user := strings.Repeat("u", 100)
		schedule := strings.Repeat("1,", 80) + "1 * * * *"
		writeCronFile(t, root, "etc/crontab", schedule+" "+user+" /bin/true\n")
		answer := readCronJobsQuickly(t, root)
		assert.True(t, answer.Truncated)
		require.Len(t, answer.Entries, 1)
		assert.Len(t, answer.Entries[0].User, cronMaxUser)
		assert.Len(t, answer.Entries[0].Schedule, cronMaxSchedule)
	})

	t.Run("source", func(t *testing.T) {
		root := t.TempDir()
		name := strings.Repeat("n", 230) // valid file name, path longer than 200
		writeCronFile(t, root, "etc/cron.d/"+name, "@daily root /bin/true\n")
		answer := readCronJobsQuickly(t, root)
		assert.True(t, answer.Truncated)
		require.Len(t, answer.Entries, 1)
		assert.Len(t, answer.Entries[0].Source, cronMaxSource)
	})

	t.Run("files", func(t *testing.T) {
		root := t.TempDir()
		for i := range cronMaxFiles + 10 {
			writeCronFile(t, root, filepath.Join("etc/cron.d", fmt.Sprintf("f%04d", i)), "# nothing\n")
		}
		writeCronFile(t, root, "var/spool/cron/crontabs/henry", "@daily /bin/late\n")
		writeCronFile(t, root, "etc/cron.daily/late", "")
		answer := readCronJobsQuickly(t, root)
		assert.True(t, answer.Truncated)
		assert.Empty(t, answer.Entries, "files beyond the cap are not read")
	})

	t.Run("names per directory", func(t *testing.T) {
		root := t.TempDir()
		dir := filepath.Join(root, "etc/cron.d")
		require.NoError(t, os.MkdirAll(dir, 0o755))
		for i := range cronMaxDirNames - 1 {
			require.NoError(t, os.WriteFile(filepath.Join(dir, fmt.Sprintf("skipped.%05d", i)), nil, 0o644))
		}
		answer := readCronJobsQuickly(t, root)
		assert.False(t, answer.Truncated, "under the listing cap")
		for i := cronMaxDirNames - 1; i < cronMaxDirNames+50; i++ {
			require.NoError(t, os.WriteFile(filepath.Join(dir, fmt.Sprintf("skipped.%05d", i)), nil, 0o644))
		}
		answer = readCronJobsQuickly(t, root)
		assert.True(t, answer.Truncated, "names beyond the listing cap are not read")
		assert.Empty(t, answer.Entries)
	})

	t.Run("unreadable", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("permissions are not enforced for root")
		}
		root := t.TempDir()
		for i := range cronMaxUnreadable + 5 {
			path := writeCronFile(t, root, filepath.Join("etc/cron.d", fmt.Sprintf("u%04d", i)), "")
			require.NoError(t, os.Chmod(path, 0))
		}
		answer := readCronJobsQuickly(t, root)
		assert.True(t, answer.Truncated)
		assert.Len(t, answer.Unreadable, cronMaxUnreadable)
	})
}

func TestCronHostRoot(t *testing.T) {
	t.Setenv("INFRARR_AGENT_HOST_ROOT", "")
	assert.Equal(t, "", cronHostRoot())
	t.Setenv("INFRARR_AGENT_HOST_ROOT", "/")
	assert.Equal(t, "", cronHostRoot(), "/ means no prefix")
	t.Setenv("INFRARR_AGENT_HOST_ROOT", "/hostfs/")
	assert.Equal(t, "/hostfs", cronHostRoot())
	t.Setenv("INFRARR_AGENT_HOST_ROOT", "hostfs")
	assert.Equal(t, "", cronHostRoot(), "a relative HOST_ROOT is ignored")
	t.Setenv("INFRARR_AGENT_HOST_ROOT", "./x")
	assert.Equal(t, "", cronHostRoot())
}

func TestCronHandler(t *testing.T) {
	root := t.TempDir()
	writeCronFile(t, root, "etc/crontab", "@daily root /bin/true\n")
	t.Setenv("INFRARR_AGENT_HOST_ROOT", root)

	var sent any
	hctx := &HandlerContext{
		Agent:   &Agent{},
		Request: &common.HubRequest[cbor.RawMessage]{Action: common.GetCronJobs, Data: cbor.RawMessage{0x63, 'b', 'a', 'd'}},
		SendResponse: func(data any, _ *uint32) error {
			sent = data
			return nil
		},
	}
	handler, ok := NewHandlerRegistry().GetHandler(common.GetCronJobs)
	require.True(t, ok)
	require.NoError(t, handler.Handle(hctx), "request data is ignored")
	answer, ok := sent.(common.CronAnswer)
	require.True(t, ok)
	require.Len(t, answer.Entries, 1)
	assert.Equal(t, "/etc/crontab", answer.Entries[0].Source, "reported without the HOST_ROOT prefix")

	t.Setenv("INFRARR_AGENT_SKIP_CRON", "true")
	sent = nil
	err := handler.Handle(hctx)
	require.EqualError(t, err, "cron disabled by setting")
	assert.Nil(t, sent)
}

func TestCronAnswerOverSSH(t *testing.T) {
	root := t.TempDir()
	writeCronFile(t, root, "etc/cron.d/job", "#@weekly root /bin/old\n")
	t.Setenv("INFRARR_AGENT_HOST_ROOT", root)
	signer := newTestSigner(t)
	ra := startTestAgent(t, signer.PublicKey())

	resp := sshRequest(t, ra.addr, signer, common.GetCronJobs)
	require.Empty(t, resp.Error)
	var raw map[int]cbor.RawMessage
	require.NoError(t, cbor.Unmarshal(resp.Data, &raw))
	assert.Len(t, raw, 3)
	var answer common.CronAnswer
	require.NoError(t, cbor.Unmarshal(resp.Data, &answer))
	assert.Equal(t, []common.CronEntry{{Source: "/etc/cron.d/job", User: "root", Schedule: "@weekly", Command: "/bin/old", Line: 1, Disabled: true}}, answer.Entries)

	t.Setenv("INFRARR_AGENT_SKIP_CRON", "true")
	resp = sshRequest(t, ra.addr, signer, common.GetCronJobs)
	assert.Equal(t, "cron disabled by setting", resp.Error)
}

func TestCronCapability(t *testing.T) {
	root := t.TempDir()
	t.Setenv("INFRARR_AGENT_HOST_ROOT", root)
	t.Setenv("INFRARR_AGENT_SKIP_CRON", "")
	assert.Equal(t, "no readable crontab", (&Agent{}).capabilities().Unavailable[featureCron])

	writeCronFile(t, root, "var/spool/cron/ivan", "# empty but readable\n")
	caps := (&Agent{}).capabilities()
	assert.Contains(t, caps.Features, featureCron)
	assert.NotContains(t, caps.Unavailable, featureCron)

	t.Setenv("INFRARR_AGENT_SKIP_CRON", "true")
	assert.Equal(t, "disabled by setting", (&Agent{}).capabilities().Unavailable[featureCron])
}

func TestCronCapabilityCountsRunPartsDirectories(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "etc/cron.weekly"), 0o755))
	assert.True(t, cronAvailable(root), "a listable run-parts directory is a readable source")
}

func TestCronHiddenWiderMarkers(t *testing.T) {
	cases := []struct{ line, want string }{
		{"MYSQL_PWD=hunter2", "MYSQL_PWD=<hidden>"},
		{"BEARER=abc", "BEARER=<hidden>"},
		{"SESSION_COOKIE=abc", "SESSION_COOKIE=<hidden>"},
		{"SLACK_WEBHOOK=https://hooks.example.invalid/x", "SLACK_WEBHOOK=<hidden>"},
		{"HASH_SALT=abc", "HASH_SALT=<hidden>"},
		{"BACKUP_URL=ftp://user:pa/ss@host/dir", "BACKUP_URL=<hidden>"},
		{"BACKUP_URL=ftp://user:pa ss@host/dir", "BACKUP_URL=<hidden>"},
		{"MIRROR=https://mirror.example.invalid/debian", "MIRROR=https://mirror.example.invalid/debian"},
	}
	for _, c := range cases {
		entry, ok := parseCronEnv(c.line)
		require.True(t, ok, c.line)
		assert.Equal(t, c.want, entry.Command, c.line)
	}
}

func TestCronStockExampleLineIsNotAJob(t *testing.T) {
	root := t.TempDir()
	writeCronFile(t, root, "etc/crontab", strings.Join([]string{
		"# Example of job definition:",
		"# .---------------- minute (0 - 59)",
		"# |  .------------- hour (0 - 23)",
		"# *  *  *  *  * user-name command to be executed",
		"# *  *  *  *  * root command to be executed",
		"# 17 *  *  *  * user-name /bin/x",
		"# 17 *  *  *  * root /bin/old",
	}, "\n"))
	answer := readCronJobsQuickly(t, root)
	assert.Equal(t, []common.CronEntry{
		{Source: "/etc/crontab", User: "root", Schedule: "17 * * * *", Command: "/bin/old", Line: 7, Disabled: true},
	}, answer.Entries)
}

func TestCronRunPartsNameRules(t *testing.T) {
	scripts := []string{"0yum-daily.cron", "backup", "old~", "tool.rpmnew", "tool.rpmsave", "tool.rpmorig", "edit.swp", "rcs,v", "comma,"}
	layout := func(t *testing.T, marker string) common.CronAnswer {
		root := t.TempDir()
		if marker != "" {
			writeCronFile(t, root, marker, "x\n")
		}
		for _, name := range scripts {
			path := writeCronFile(t, root, "etc/cron.daily/"+name, "")
			require.NoError(t, os.Chmod(path, 0o755))
		}
		plain := writeCronFile(t, root, "etc/cron.daily/not-executable", "")
		require.NoError(t, os.Chmod(plain, 0o644))
		return readCronJobsQuickly(t, root)
	}
	disabled := func(answer common.CronAnswer) map[string]bool {
		got := map[string]bool{}
		for _, e := range answer.Entries {
			got[strings.TrimPrefix(e.Command, "/etc/cron.daily/")] = e.Disabled
		}
		return got
	}

	t.Run("RHEL and others", func(t *testing.T) {
		assert.Equal(t, map[string]bool{
			"0yum-daily.cron": false, "backup": false, "old~": true, "tool.rpmnew": true,
			"tool.rpmsave": true, "tool.rpmorig": true, "edit.swp": true, "rcs,v": true,
			"comma,": true, "not-executable": true,
		}, disabled(layout(t, "")))
	})
	for _, marker := range []string{"etc/debian_version", "etc/alpine-release"} {
		t.Run(marker, func(t *testing.T) {
			assert.Equal(t, map[string]bool{
				"0yum-daily.cron": true, "backup": false, "old~": true, "tool.rpmnew": true,
				"tool.rpmsave": true, "tool.rpmorig": true, "edit.swp": true, "rcs,v": true,
				"comma,": true, "not-executable": true,
			}, disabled(layout(t, marker)))
		})
	}
	t.Run("symlinked marker is not followed", func(t *testing.T) {
		root := t.TempDir()
		require.NoError(t, os.MkdirAll(filepath.Join(root, "etc"), 0o755))
		require.NoError(t, os.Symlink(filepath.Join(t.TempDir(), "debian_version"), filepath.Join(root, "etc/debian_version")))
		path := writeCronFile(t, root, "etc/cron.daily/0yum-daily.cron", "")
		require.NoError(t, os.Chmod(path, 0o755))
		answer := readCronJobsQuickly(t, root)
		require.Len(t, answer.Entries, 1)
		assert.True(t, answer.Entries[0].Disabled, "the link itself is lstat-ed (never followed), so it marks Debian")
	})
}

func TestCronRunPartsSymlinks(t *testing.T) {
	bothResolvers(t, func(t *testing.T) {
		root := t.TempDir()
		writeCronFile(t, root, "etc/debian_version", "13.0\n")
		require.NoError(t, os.MkdirAll(filepath.Join(root, "etc/cron.daily"), 0o755))
		require.NoError(t, os.Symlink("/usr/share/tool/daily", filepath.Join(root, "etc/cron.daily/tool")))
		require.NoError(t, os.Symlink("/usr/share/tool/x.sh", filepath.Join(root, "etc/cron.daily/tool.sh")))
		require.NoError(t, os.Symlink(t.TempDir(), filepath.Join(root, "etc/cron.weekly")))
		answer := readCronJobsQuickly(t, root)
		assert.Equal(t, []common.CronEntry{
			{Source: "/etc/cron.daily", User: "root", Schedule: "@daily", Command: "/etc/cron.daily/tool"},
			{Source: "/etc/cron.daily", User: "root", Schedule: "@daily", Command: "/etc/cron.daily/tool.sh", Disabled: true},
		}, answer.Entries)
		assert.Equal(t, []string{"/etc/cron.weekly"}, answer.Unreadable, "a symlinked run-parts directory is unreadable")
	})
}

func TestCronSourceLinksOutsideUserDirsAreUnreadable(t *testing.T) {
	bothResolvers(t, func(t *testing.T) {
		root := t.TempDir()
		writeCronFile(t, root, "etc/cron.daily/job", "")
		require.NoError(t, os.Symlink("/etc/cron.daily", filepath.Join(root, "etc/cron.weekly")))
		require.NoError(t, os.Symlink("cron.daily", filepath.Join(root, "etc/cron.monthly")))
		writeCronFile(t, root, "etc/crontabs/root", "@daily /bin/true\n")
		require.NoError(t, os.Symlink("/etc/crontabs", filepath.Join(root, "etc/cron.d")))
		answer := readCronJobsQuickly(t, root)
		assert.Equal(t, []string{"/etc/cron.d", "/etc/cron.weekly", "/etc/cron.monthly"}, answer.Unreadable)
		require.Len(t, answer.Entries, 2)
		assert.Equal(t, "/etc/crontabs/root", answer.Entries[0].Source)
		assert.Equal(t, "/etc/cron.daily/job", answer.Entries[1].Command)
	})
}

func TestCronScriptsBeyondDirectoryCapUseNoFileBudget(t *testing.T) {
	root := t.TempDir()
	for i := range 300 {
		writeCronFile(t, root, fmt.Sprintf("etc/cron.daily/s%04d", i), "")
	}
	writeCronFile(t, root, "etc/cron.weekly/weekly-job", "")
	answer := readCronJobsQuickly(t, root)
	assert.True(t, answer.Truncated)
	require.Len(t, answer.Entries, cronMaxPerFile+1)
	assert.Equal(t, "/etc/cron.weekly/weekly-job", answer.Entries[cronMaxPerFile].Command)
}

func TestCronAlpineLayout(t *testing.T) {
	bothResolvers(t, func(t *testing.T) {
		for _, target := range []string{"/etc/crontabs", "../../../etc/crontabs", "/etc/./crontabs/"} {
			t.Run(target, func(t *testing.T) {
				root := t.TempDir()
				writeCronFile(t, root, "etc/alpine-release", "3.23.0\n")
				writeCronFile(t, root, "etc/crontabs/root", "*/15 * * * * run-parts /etc/periodic/15min\n")
				require.NoError(t, os.MkdirAll(filepath.Join(root, "var/spool/cron"), 0o755))
				require.NoError(t, os.Symlink(target, filepath.Join(root, "var/spool/cron/crontabs")))
				answer := readCronJobsQuickly(t, root)
				assert.Empty(t, answer.Unreadable)
				assert.Equal(t, []common.CronEntry{
					{Source: "/etc/crontabs/root", User: "root", Schedule: "*/15 * * * *", Command: "run-parts /etc/periodic/15min", Line: 1},
				}, answer.Entries)
				assert.True(t, cronAvailable(root))
			})
		}
	})

	t.Run("link to a source that is not read", func(t *testing.T) {
		root := t.TempDir()
		require.NoError(t, os.MkdirAll(filepath.Join(root, "var/spool/cron"), 0o755))
		require.NoError(t, os.Symlink("/etc/crontabs", filepath.Join(root, "var/spool/cron/crontabs")))
		answer := readCronJobsQuickly(t, root)
		assert.Equal(t, []string{"/var/spool/cron/crontabs"}, answer.Unreadable, "/etc/crontabs is missing")
	})

	t.Run("link elsewhere", func(t *testing.T) {
		root := t.TempDir()
		writeCronFile(t, root, "etc/crontabs/root", "@daily /bin/true\n")
		require.NoError(t, os.MkdirAll(filepath.Join(root, "var/spool/cron"), 0o755))
		require.NoError(t, os.Symlink("/etc/crontabs/../shadow", filepath.Join(root, "var/spool/cron/crontabs")))
		answer := readCronJobsQuickly(t, root)
		assert.Equal(t, []string{"/var/spool/cron/crontabs"}, answer.Unreadable)
	})
}

func TestCronUnreadableDeduplicated(t *testing.T) {
	got := readCronJobsWith(func(w cronWalk) {
		w.unreadable("/etc/cron.d")
		w.unreadable("/var/spool/cron")
		w.unreadable("/etc/cron.d")
	})
	assert.Equal(t, []string{"/etc/cron.d", "/var/spool/cron"}, got.Unreadable)
}
