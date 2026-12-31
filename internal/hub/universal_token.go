package hub

import (
	"fmt"
	"log/slog"
	"os"
	"strings"

	"github.com/henrygd/beszel/internal/hub/utils"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

// seedUniversalToken stores the token from TOKEN or TOKEN_FILE as the permanent universal token of
// the USER_EMAIL user, so agents can register with a token generated before the hub is deployed.
// The same variables configure the token on the agent. The value is applied on every start, so it
// replaces a token set in the UI and changing it rotates the token.
func seedUniversalToken(app core.App) error {
	token, err := universalTokenFromEnv()
	if err != nil || token == "" {
		return err
	}
	email, _ := utils.GetEnv("USER_EMAIL")
	if email == "" {
		slog.Warn("TOKEN or TOKEN_FILE is set without USER_EMAIL, so the universal token was not set")
		return nil
	}
	user, err := app.FindAuthRecordByEmail("users", email)
	if err != nil {
		slog.Warn("No user matches USER_EMAIL, so the universal token was not set", "email", email)
		return nil
	}
	record, err := app.FindFirstRecordByFilter("universal_tokens", "user = {:user}", dbx.Params{"user": user.Id})
	if err != nil {
		collection, err := app.FindCachedCollectionByNameOrId("universal_tokens")
		if err != nil {
			return err
		}
		record = core.NewRecord(collection)
		record.Set("user", user.Id)
	}
	record.Set("token", token)
	return app.Save(record)
}

// universalTokenFromEnv reads TOKEN, then TOKEN_FILE, the same way the agent does.
func universalTokenFromEnv() (string, error) {
	if token, _ := utils.GetEnv("TOKEN"); token != "" {
		return token, nil
	}
	path, _ := utils.GetEnv("TOKEN_FILE")
	if path == "" {
		return "", nil
	}
	contents, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("reading TOKEN_FILE: %w", err)
	}
	var token string
	for line := range strings.Lines(string(contents)) {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if token != "" {
			return "", fmt.Errorf("%s must contain a single token", path)
		}
		token = line
	}
	return token, nil
}
