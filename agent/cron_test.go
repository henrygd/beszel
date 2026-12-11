//go:build testing && unix

package agent

import (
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
)

// writeCronFile writes content at root+rel, creating its directory.
func writeCronFile(t *testing.T, root, rel, content string) string {
	t.Helper()
	path := filepath.Join(root, rel)
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
	return path
}

// readCronJobsQuickly fails the test instead of hanging when a read blocks.
func readCronJobsQuickly(t *testing.T, root string) common.CronAnswer {
	t.Helper()
	done := make(chan common.CronAnswer, 1)
	go func() { done <- readCronJobs(root) }()
	select {
	case answer := <-done:
		return answer
	case <-time.After(5 * time.Second):
		t.Fatal("readCronJobs did not return")
		return common.CronAnswer{}
	}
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

	answer := readCronJobsQuickly(t, root)
	assert.False(t, answer.Truncated)
	assert.Empty(t, answer.Unreadable)
	assert.NotNil(t, answer.Entries)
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
	}, answer.Entries)
}

func TestCronHiddenEnvValues(t *testing.T) {
	root := t.TempDir()
	writeCronFile(t, root, "etc/crontab", strings.Join([]string{
		"API_KEY=abc123",
		"github_token = ghp_example",
		"ClientSecret=s3cr3t",
		"DB_PASSWORD=\"hunter2\"",
		"SMTP_PASSWD=pw",
		"AWS_CREDENTIALS_FILE=/x/y",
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
		"SMTP_PASSWD=<hidden>",
		"AWS_CREDENTIALS_FILE=<hidden>",
		"HOME=/root",
	}, commands)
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

func TestCronSymlinksAndSpecialFiles(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "shadow")
	require.NoError(t, os.WriteFile(outside, []byte("@daily root /bin/leaked\nsecret:line\n"), 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "etc/cron.d"), 0o755))
	require.NoError(t, os.Symlink(outside, filepath.Join(root, "etc/crontab")))
	require.NoError(t, os.Symlink(outside, filepath.Join(root, "etc/cron.d/link")))
	require.NoError(t, syscall.Mkfifo(filepath.Join(root, "etc/cron.d/fifo"), 0o644))
	require.NoError(t, os.Mkdir(filepath.Join(root, "etc/cron.d/dirjob"), 0o755))
	writeCronFile(t, root, "etc/cron.d/dirjob/inner", "@daily root /bin/inner\n")
	writeCronFile(t, root, "etc/cron.d/real", "@daily root /bin/real\n")
	require.NoError(t, os.MkdirAll(filepath.Join(root, "var/spool/cron/crontabs"), 0o755))
	require.NoError(t, os.Symlink(outside, filepath.Join(root, "var/spool/cron/crontabs/gina")))

	answer := readCronJobsQuickly(t, root)
	require.Len(t, answer.Entries, 1)
	assert.Equal(t, "/bin/real", answer.Entries[0].Command)
	assert.Equal(t, []string{"/etc/crontab"}, answer.Unreadable, "a symlinked /etc/crontab is unreadable")
	data, err := cbor.Marshal(answer)
	require.NoError(t, err)
	assert.NotContains(t, string(data), "leaked")
	assert.NotContains(t, string(data), "secret")
}

func TestCronOpenRefusesSymlinkAndFifo(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	require.NoError(t, os.WriteFile(target, []byte("x"), 0o644))
	require.NoError(t, os.Symlink(target, filepath.Join(dir, "link")))
	require.NoError(t, syscall.Mkfifo(filepath.Join(dir, "fifo"), 0o644))

	_, err := readCronFile(filepath.Join(dir, "link"))
	assert.Error(t, err, "a symlink swapped in after listing is not followed")
	_, err = readCronFile(filepath.Join(dir, "fifo"))
	assert.ErrorIs(t, err, errNotRegular)
	_, err = readCronFile(dir)
	assert.ErrorIs(t, err, errNotRegular)
	read, err := readCronFile(target)
	require.NoError(t, err)
	assert.Equal(t, "x", string(read.data))
	assert.False(t, read.cut)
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
		writeCronFile(t, root, "etc/crontab", b.String())
		answer := readCronJobsQuickly(t, root)
		assert.True(t, answer.Truncated)
		assert.Len(t, answer.Entries, cronMaxEntries)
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
		answer := readCronJobsQuickly(t, root)
		assert.True(t, answer.Truncated)
		assert.Empty(t, answer.Entries, "files beyond the cap are not read")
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
