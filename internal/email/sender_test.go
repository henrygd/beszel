//go:build testing

package email_test

import (
	"net"
	"net/mail"
	"net/textproto"
	"strings"
	"testing"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"ganigeorgiev.com/pocketbase/pocketbase/mails"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/hook"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/mailer"
	beszelTests "github.com/henrygd/beszel/internal/tests"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// startSMTPServer accepts one message and returns its raw source on the channel.
func startSMTPServer(t *testing.T) (int, <-chan string) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })

	received := make(chan string, 1)
	go func() {
		defer close(received)
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		text := textproto.NewConn(conn)
		_ = text.PrintfLine("220 test")
		for {
			line, err := text.ReadLine()
			if err != nil {
				return
			}
			switch command, _, _ := strings.Cut(line, " "); command {
			case "DATA":
				_ = text.PrintfLine("354 go ahead")
				data, err := text.ReadDotBytes()
				if err != nil {
					return
				}
				received <- string(data)
				_ = text.PrintfLine("250 ok")
			case "QUIT":
				_ = text.PrintfLine("221 bye")
				return
			default:
				_ = text.PrintfLine("250 ok")
			}
		}
	}()
	return listener.Addr().(*net.TCPAddr).Port, received
}

func TestSMTPSenderName(t *testing.T) {
	hub, user := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()

	var client mailer.Mailer
	hub.OnMailerSend().Bind(&hook.Handler[*core.MailerEvent]{
		Func: func(e *core.MailerEvent) error {
			e.Mailer = client
			return e.Next()
		},
		Priority: -1, // after the test app sets its own mailer
	})

	tests := []struct {
		name       string
		senderName string
		header     string // expected raw From header, if it matters
		parsed     string // expected display name
	}{
		{"plain", "Beszel", `"Beszel" <noreply@example.com>`, "Beszel"},
		{"brackets", "Example [Label]", `"Example [Label]" <noreply@example.com>`, "Example [Label]"},
		{"comma", "Example, Inc", `"Example, Inc" <noreply@example.com>`, "Example, Inc"},
		{"inner quotes", `My "main" hub`, `"My \"main\" hub" <noreply@example.com>`, `My "main" hub`},
		{"already quoted", `"Example [Label]"`, `"Example [Label]" <noreply@example.com>`, "Example [Label]"},
		{"non-ASCII", "Überwachung", "", "Überwachung"},
		{"non-ASCII with brackets", "Büro [Label]", "", "Büro [Label]"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			port, received := startSMTPServer(t)
			client = &mailer.SMTPClient{Host: "127.0.0.1", Port: port}
			hub.Settings().Meta.SenderName = tt.senderName
			hub.Settings().Meta.SenderAddress = "noreply@example.com"

			require.NoError(t, mails.SendRecordAuthAlert(hub, user, "test login"))

			message, err := mail.ReadMessage(strings.NewReader(<-received))
			require.NoError(t, err)
			from := message.Header.Get("From")
			if tt.header != "" {
				assert.Equal(t, tt.header, from)
			}
			// special characters must not appear outside of a quoted string
			if !strings.HasPrefix(from, `"`) {
				assert.NotContains(t, from, "[")
			}
			address, err := mail.ParseAddress(from)
			require.NoError(t, err, "From header should be a valid address: %s", from)
			assert.Equal(t, tt.parsed, address.Name)
			assert.Equal(t, "noreply@example.com", address.Address)
		})
	}
}

func TestSenderNameUnchangedForOtherMailers(t *testing.T) {
	hub, user := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()
	hub.Settings().Meta.SenderName = "Example [Label]"

	require.NoError(t, mails.SendRecordAuthAlert(hub, user, "test login"))

	// only the SMTP client needs a formatted name, sendmail would quote it twice
	assert.Equal(t, "Example [Label]", hub.TestMailer.LastMessage().From.Name)
}
