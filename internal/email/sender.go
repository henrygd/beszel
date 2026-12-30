package email

import (
	"net/mail"
	"strings"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/mailer"
)

// BindSenderName makes sure the sender name of every email sent over SMTP is
// valid in the From header.
func BindSenderName(app core.App) {
	app.OnMailerSend().BindFunc(formatSenderName)
}

// formatSenderName quotes or encodes the sender name for PocketBase's SMTP
// client, which writes it to the From header as is. The sendmail client already
// does this itself.
func formatSenderName(e *core.MailerEvent) error {
	if _, ok := e.Mailer.(*mailer.SMTPClient); ok {
		// copy the message so that the caller can safely reuse the original
		message := *e.Message
		message.From.Name = formatDisplayName(message.From.Name)
		e.Message = &message
	}
	return e.Next()
}

// formatDisplayName returns name as an RFC 5322 display name.
func formatDisplayName(name string) string {
	if name == "" {
		return ""
	}
	// Keep a name that is already quoted in the settings, which was the only way
	// to get a valid header before. Quoting it again would show the quotes.
	if strings.HasPrefix(name, `"`) {
		if _, err := mail.ParseAddress(name + " <a@b>"); err == nil {
			return name
		}
	}
	address := mail.Address{Name: name}
	return strings.TrimSuffix(address.String(), " <@>")
}
