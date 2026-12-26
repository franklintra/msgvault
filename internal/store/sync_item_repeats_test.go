package store_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.kenn.io/msgvault/internal/store"
	"go.kenn.io/msgvault/internal/testutil/storetest"
)

func TestStore_PruneRepeatedSyncItems(t *testing.T) {
	require := require.New(t)
	assert := assert.New(t)
	f := storetest.New(t)
	other, err := f.Store.GetOrCreateSource("imap", "other@example.com")
	require.NoError(err)

	type outcome struct{ id, status, kind, message string }
	failed := func(id, message string) outcome {
		return outcome{id, store.SyncRunItemStatusError, "fetch_error", message}
	}
	run := func(sourceID int64, syncType string, outcomes ...outcome) int64 {
		runID, err := f.Store.StartSync(sourceID, syncType)
		require.NoError(err)
		for _, o := range outcomes {
			require.NoError(f.Store.RecordSyncRunItem(store.SyncRunItem{
				SyncRunID: runID, SourceMessageID: o.id, Phase: "fetch",
				Status: o.status, ErrorKind: o.kind, ErrorMessage: o.message,
			}))
		}
		require.NoError(f.Store.CompleteSync(runID, ""))
		return runID
	}
	count := func(runID int64) int64 {
		n, err := f.Store.CountSyncRunItems(runID, "")
		require.NoError(err)
		return n
	}
	resolved := outcome{"reopened", store.SyncRunItemStatusResolved, "acquired", "acquired"}

	imported := run(f.Source.ID, "import-mbox", failed("imported", "gone"))
	first := run(f.Source.ID, "full", failed("imported", "gone"), failed("stuck", "timeout"), failed("reopened", "timeout"), failed("changed", "timeout"))
	second := run(f.Source.ID, "full", failed("stuck", "timeout"), resolved, failed("changed", "refused"))
	last := run(f.Source.ID, "full", failed("stuck", "timeout"), failed("reopened", "timeout"))
	otherRun := run(other.ID, "full", failed("stuck", "timeout"))

	before, err := f.Store.ListUnresolvedSyncItemErrors(t.Context(), f.Source.ID)
	require.NoError(err)
	require.Len(before, 4)

	deleted, err := f.Store.PruneRepeatedSyncItemsContext(t.Context())
	require.NoError(err)
	assert.Equal(int64(2), deleted, "only the two older copies of the stuck error")

	after, err := f.Store.ListUnresolvedSyncItemErrors(t.Context(), f.Source.ID)
	require.NoError(err)
	assert.Equal(before, after, "the latest outcome of every message stays")
	assert.Equal(int64(1), count(imported), "an import's error outlasts incremental runs, so a sync's copy does not replace it")
	assert.Equal(int64(3), count(first), "a resolution or another message in between keeps the older error")
	assert.Equal(int64(2), count(second))
	assert.Equal(int64(2), count(last))
	assert.Equal(int64(1), count(otherRun), "sources are independent")

	deleted, err = f.Store.PruneRepeatedSyncItemsContext(t.Context())
	require.NoError(err)
	assert.Zero(deleted)
}
