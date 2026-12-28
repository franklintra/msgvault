package slack

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewMessagesArchiveOnlyWhatSearchFound(t *testing.T) {
	t.Parallel()
	assert := assert.New(t)
	require := require.New(t)
	f := testWorkspace(t)
	now := time.Date(2024, 6, 10, 12, 0, 0, 0, time.UTC)
	rootTS := tsFormat(now.Add(-48 * time.Hour))
	f.convs = []*fakeConv{
		{ID: "C01", Name: "general", Kind: "public", Members: []string{"UME"}, Msgs: []fakeMsg{{TS: rootTS, User: "UME", Text: "Root"}}},
		{ID: "C02", Name: "quiet", Kind: "public", Members: []string{"UME"}, Msgs: []fakeMsg{{TS: rootTS, User: "UME", Text: "Quiet"}}},
		{ID: "D01", Kind: "im", IMUser: "UALICE", Msgs: []fakeMsg{{TS: rootTS, User: "UALICE", Text: "DM root"}}},
	}
	imp, opts := testImporter(t, f)
	imp.now = func() time.Time { return now }
	for range 3 {
		_, err := imp.Import(t.Context(), opts)
		require.NoError(err)
	}
	before, err := imp.loadResumeState(t.Context(), imp.sourceID)
	require.NoError(err)

	newTS, replyTS := tsFormat(now.Add(30*time.Minute)), tsFormat(now.Add(31*time.Minute))
	f.mu.Lock()
	f.convs[0].Msgs[0].Replies = []fakeMsg{{TS: replyTS, ThreadTS: rootTS, User: "UALICE", Text: "Late reply"}}
	f.convs[2].Msgs = append(f.convs[2].Msgs, fakeMsg{TS: newTS, User: "UALICE", Text: "New DM"})
	var read []string
	f.onHistory = func(channel string) { read = append(read, channel) }
	f.mu.Unlock()
	now = now.Add(time.Hour)

	hits, err := imp.client.LatestMessages(t.Context(), now)
	require.NoError(err)
	require.GreaterOrEqual(len(hits), 2)
	assert.Equal("C01:"+replyTS, hits[0].SourceMessageID(), "newest first")
	assert.True(hits[0].IsReply())
	assert.Equal("D01:"+newTS, hits[1].SourceMessageID())
	assert.False(hits[1].IsReply())

	f.mu.Lock()
	f.onSearch = func(query string, _ int) { assert.Fail("the quick import must not search", query) }
	f.mu.Unlock()
	opts.NewMessages = hits[:2]
	sum, err := imp.Import(t.Context(), opts)
	require.NoError(err)
	assert.Equal(2, sum.ConversationsProcessed)
	assert.ElementsMatch([]string{"C01", "D01"}, read, "one history page each, no thread audit")
	found, err := imp.store.MessageExistsBatchContext(t.Context(), sum.SourceID, []string{"C01:" + replyTS, "D01:" + newTS})
	require.NoError(err)
	assert.Len(found, 2)

	after, err := imp.loadResumeState(t.Context(), sum.SourceID)
	require.NoError(err)
	assert.Equal(before.SweepWatermark, after.SweepWatermark, "reply coverage stays with the full runs")
	assert.Equal(before.Conversations["C02"], after.Conversations["C02"])
	assert.Empty(after.Conversations["C01"].PendingThreads)
}

func TestNewMessagesOfUnjoinedChannelAreReported(t *testing.T) {
	t.Parallel()
	f := testWorkspace(t)
	imp, opts := testImporter(t, f)
	opts.NewMessages = []SearchMatch{{ChannelID: "C99", TS: ts(1)}}
	sum, err := imp.Import(t.Context(), opts)
	require.NoError(t, err)
	assert.Zero(t, sum.ConversationsProcessed)
	assert.Equal(t, []string{"C99"}, sum.UnavailableChannels)
}
