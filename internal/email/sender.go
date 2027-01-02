package email

import (
	"net/mail"
	"strconv"
	"strings"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/mailer"
)

// BindSenderName quotes or encodes the sender name of emails sent over SMTP,
// because PocketBase's SMTP client writes it to the From header as is.
func BindSenderName(app core.App) {
	app.OnMailerSend().BindFunc(func(e *core.MailerEvent) error {
		if _, ok := e.Mailer.(*mailer.SMTPClient); ok {
			e.Message.From.Name = formatDisplayName(e.Message.From.Name)
		}
		return e.Next()
	})
}

// formatDisplayName returns name as an RFC 5322 display name.
func formatDisplayName(name string) string {
	// the name may already be quoted in the settings as a workaround
	if unquoted, err := strconv.Unquote(name); err == nil {
		name = unquoted
	}
	if name == "" {
		return ""
	}
	address := mail.Address{Name: name}
	return strings.TrimSuffix(address.String(), " <@>")
}
