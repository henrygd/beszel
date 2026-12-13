//go:build testing

package systems

import (
	"testing"

	"ganigeorgiev.com/pocketbase/dbx"
	"github.com/henrygd/beszel/internal/entities/container"
	"github.com/henrygd/beszel/internal/entities/system"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCreateContainerRecordsPersistsImageUpdateAvailability(t *testing.T) {
	_, app := newTestSystemWithHub(t)

	const (
		systemID    = "system123"
		containerID = "abcdef123456"
		image       = "nginx:latest"
	)

	data := &container.Stats{
		Id:              containerID,
		Name:            "web",
		Image:           image,
		UpdateAvailable: true,
	}
	require.NoError(t, createContainerRecords(app, []*container.Stats{data}, systemID))

	var record struct {
		Image           string `db:"image"`
		UpdateAvailable bool   `db:"updatable"`
	}
	require.NoError(t, app.DB().Select("image", "updatable").From("containers").
		Where(dbx.HashExp{"id": containerID}).One(&record))
	assert.Equal(t, image, record.Image)
	assert.True(t, record.UpdateAvailable)

	data.UpdateAvailable = false
	require.NoError(t, createContainerRecords(app, []*container.Stats{data}, systemID))
	require.NoError(t, app.DB().Select("image", "updatable").From("containers").
		Where(dbx.HashExp{"id": containerID}).One(&record))
	assert.Equal(t, image, record.Image)
	assert.False(t, record.UpdateAvailable)
}

func TestCreateRecordsLeavesStoppedContainersOutOfHistory(t *testing.T) {
	t.Run("stopped containers are listed but not stored in history or counted", func(t *testing.T) {
		sys, app := newTestSystemWithHub(t)
		_, err := sys.createRecords(&system.CombinedData{Containers: []*container.Stats{
			{Id: "aaaaaaaaaaaa", Name: "web", Status: "Up 2 hours", Cpu: 1.5},
			{Id: "bbbbbbbbbbbb", Name: "old", Status: "Exited (0) 2 hours ago"},
		}})
		require.NoError(t, err)

		listed, err := app.CountRecords("containers", dbx.HashExp{"system": sys.Id})
		require.NoError(t, err)
		assert.EqualValues(t, 2, listed, "both containers should be in the live list")

		records, err := app.FindAllRecords("container_stats", dbx.HashExp{"system": sys.Id})
		require.NoError(t, err)
		require.Len(t, records, 1)
		var history []container.Stats
		require.NoError(t, records[0].UnmarshalJSONField("stats", &history))
		require.Len(t, history, 1)
		assert.Equal(t, "web", history[0].Name)

		systemRecord, err := app.FindRecordById("systems", sys.Id)
		require.NoError(t, err)
		var info system.Info
		require.NoError(t, systemRecord.UnmarshalJSONField("info", &info))
		assert.Equal(t, []uint16{1, 0}, info.Containers)
	})

	t.Run("no history record when every container is stopped", func(t *testing.T) {
		sys, app := newTestSystemWithHub(t)
		_, err := sys.createRecords(&system.CombinedData{Containers: []*container.Stats{
			{Id: "cccccccccccc", Name: "old", Status: "Exited (137) 5 minutes ago"},
		}})
		require.NoError(t, err)

		listed, err := app.CountRecords("containers", dbx.HashExp{"system": sys.Id})
		require.NoError(t, err)
		assert.EqualValues(t, 1, listed)

		history, err := app.CountRecords("container_stats", dbx.HashExp{"system": sys.Id})
		require.NoError(t, err)
		assert.Zero(t, history)
	})
}

func TestCreateContainerRecordsPersistsStack(t *testing.T) {
	_, app := newTestSystemWithHub(t)

	const containerID = "abcdef123456"

	stack := func() (string, string) {
		var record struct {
			Stack   string `db:"stack"`
			Service string `db:"service"`
		}
		require.NoError(t, app.DB().Select("stack", "service").From("containers").
			Where(dbx.HashExp{"id": containerID}).One(&record))
		return record.Stack, record.Service
	}

	data := &container.Stats{Id: containerID, Name: "web", Stack: "immich", Service: "server"}
	require.NoError(t, createContainerRecords(app, []*container.Stats{data}, "system123"))
	gotStack, gotService := stack()
	assert.Equal(t, "immich", gotStack)
	assert.Equal(t, "server", gotService)

	// a container removed from its stack is updated on conflict
	data.Stack, data.Service = "", ""
	require.NoError(t, createContainerRecords(app, []*container.Stats{data}, "system123"))
	gotStack, gotService = stack()
	assert.Equal(t, "", gotStack)
	assert.Equal(t, "", gotService)
}
