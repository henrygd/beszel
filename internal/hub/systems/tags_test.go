//go:build testing

package systems

import (
	"strings"
	"testing"
	"time"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	pbtests "ganigeorgiev.com/pocketbase/pocketbase/tests"
	"github.com/henrygd/beszel/internal/entities/system"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNormalizeTags(t *testing.T) {
	for _, tc := range []struct {
		name     string
		tags     []string
		expected []string
		err      bool
	}{
		{"nil", nil, []string{}, false},
		{"trims and collapses whitespace", []string{"  prod ", "eu   west"}, []string{"prod", "eu west"}, false},
		{"drops empty tags", []string{"", "  ", "db"}, []string{"db"}, false},
		{"drops duplicates ignoring case, keeps first spelling", []string{"Prod", "prod", "PROD "}, []string{"Prod"}, false},
		{"allows max length", []string{strings.Repeat("a", MaxTagLength)}, []string{strings.Repeat("a", MaxTagLength)}, false},
		{"counts characters, not bytes", []string{strings.Repeat("é", MaxTagLength)}, []string{strings.Repeat("é", MaxTagLength)}, false},
		{"rejects too long", []string{strings.Repeat("a", MaxTagLength+1)}, nil, true},
		{"rejects commas", []string{"a,b"}, nil, true},
		{"rejects too many", make21Tags(), nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tags, err := NormalizeTags(tc.tags)
			if tc.err {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.expected, tags)
		})
	}
}

func make21Tags() []string {
	tags := make([]string, MaxTags+1)
	for i := range tags {
		tags[i] = strings.Repeat("t", i+1)
	}
	return tags
}

func TestSystemTagsNormalizedOnSave(t *testing.T) {
	testApp, err := pbtests.NewTestApp(t.TempDir())
	require.NoError(t, err)
	t.Cleanup(testApp.Cleanup)
	testApp.OnRecordValidate("systems").BindFunc(onRecordValidate)

	users, err := testApp.FindCachedCollectionByNameOrId("users")
	require.NoError(t, err)
	user := core.NewRecord(users)
	user.SetEmail("test@example.com")
	user.SetPassword("testtesttest")
	require.NoError(t, testApp.Save(user))
	col, err := testApp.FindCachedCollectionByNameOrId("systems")
	require.NoError(t, err)
	record := core.NewRecord(col)
	record.Load(map[string]any{"name": "tagged", "host": "127.0.0.1", "port": "45876", "status": "paused", "users": []string{user.Id}})

	record.Set("tags", []string{" web ", "Web", "prod"})
	require.NoError(t, testApp.Save(record))
	record, err = testApp.FindRecordById("systems", record.Id)
	require.NoError(t, err)
	assert.Equal(t, []string{"web", "prod"}, record.GetStringSlice("tags"))

	record.Set("tags", []string{"a,b"})
	assert.Error(t, testApp.Save(record))

	// malformed values are rejected instead of clearing the tags
	for _, malformed := range []any{"prod", 1, map[string]any{"a": 1}, []any{"a", 1}, []any{"a", []string{"b"}}} {
		record.Set("tags", malformed)
		assert.Error(t, testApp.Save(record), "tags: %v", malformed)
	}
	record, err = testApp.FindRecordById("systems", record.Id)
	require.NoError(t, err)
	assert.Equal(t, []string{"web", "prod"}, record.GetStringSlice("tags"))

	// null and an empty list clear them
	for _, empty := range []any{nil, []string{}} {
		record.Set("tags", []string{"web"})
		require.NoError(t, testApp.Save(record))
		record.Set("tags", empty)
		require.NoError(t, testApp.Save(record))
		assert.Empty(t, record.GetStringSlice("tags"))
	}
}

// Tags saved in bulk while the hub is about to save the same system must not be overwritten.
func TestSystemUpdatesKeepConcurrentTagChange(t *testing.T) {
	for name, update := range map[string]func(sys *System) error{
		"agent data": func(sys *System) error {
			_, err := sys.createRecords(&system.CombinedData{})
			return err
		},
		"system down": func(sys *System) error { return sys.setDown(nil) },
	} {
		t.Run(name, func(t *testing.T) {
			sys, app := newTestSystemWithHub(t)
			tagsSaved := make(chan struct{})
			done := make(chan error, 1)
			go func() {
				done <- app.RunInTransaction(func(txApp core.App) error {
					defer close(tagsSaved)
					record, err := txApp.FindRecordById("systems", sys.Id)
					if err != nil {
						return err
					}
					record.Set("tags", []string{"prod"})
					if err := txApp.SaveNoValidate(record); err != nil {
						return err
					}
					tagsSaved <- struct{}{}
					// keep the transaction open until the update is waiting for it
					time.Sleep(50 * time.Millisecond)
					return nil
				})
			}()
			<-tagsSaved
			require.NoError(t, update(sys))
			require.NoError(t, <-done)

			record, err := app.FindRecordById("systems", sys.Id)
			require.NoError(t, err)
			assert.Equal(t, []string{"prod"}, record.GetStringSlice("tags"))
		})
	}
}
