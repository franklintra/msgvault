package cmd

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.kenn.io/msgvault/internal/slack"
)

func TestSlackWatchQueuesOnlyMissingMessages(t *testing.T) {
	t.Parallel()
	assert := assert.New(t)
	const source = "T01:UME"
	now := time.Unix(1_800_000_000, 0)
	old := slack.SearchMatch{ChannelID: "C01", TS: "1799999000.000100"}
	fresh := slack.SearchMatch{ChannelID: "D01", TS: "1799999990.000100"}
	unjoined := slack.SearchMatch{ChannelID: "C99", TS: "1799999995.000100"}
	hits := []slack.SearchMatch{unjoined, fresh, old}
	archived := map[string]int64{old.SourceMessageID(): 1}
	w := newSlackWatch()

	assert.True(w.queue(source, w.candidates(source, hits, now), archived))
	assert.Equal([]slack.SearchMatch{unjoined, fresh}, w.take()[source])
	assert.Empty(w.take(), "taken once")
	w.ignore(source, []string{"C99"}, now.Add(slackWatchIgnore))

	assert.Equal([]slack.SearchMatch{fresh}, w.candidates(source, hits, now), "a message that was not archived gets a second try")
	assert.True(w.queue(source, []slack.SearchMatch{fresh}, nil))
	w.take()
	assert.Empty(w.candidates(source, hits, now), "then it is left to the scheduled sync")

	later := now.Add(slackWatchIgnore)
	next := slack.SearchMatch{ChannelID: "C99", TS: "1800003600.000100"}
	assert.Equal([]slack.SearchMatch{next}, w.candidates(source, []slack.SearchMatch{next}, later))
	assert.False(w.queue(source, []slack.SearchMatch{next}, map[string]int64{next.SourceMessageID(): 2}), "already archived by a sync")
	assert.Equal(10*time.Second, slackHitAge(fresh, now))
}
