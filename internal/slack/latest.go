package slack

import (
	"context"
	"fmt"
	"slices"
	"time"
)

// SourceMessageID is the archive identity of the message this hit points to.
func (m SearchMatch) SourceMessageID() string { return sourceMessageID(m.ChannelID, m.TS) }

// IsReply reports whether the hit is known to be a reply inside a thread.
func (m SearchMatch) IsReply() bool { return m.RootTS != "" && m.RootTS != m.TS }

// LatestMessages returns the newest messages of every conversation the user can
// search, newest first, in one request. It is a hint for what to import, never
// proof of coverage: the index can lag, and one page is all it reads.
func (c *Client) LatestMessages(ctx context.Context, now time.Time) ([]SearchMatch, error) {
	// after: excludes the named day, in the user's timezone; two days back is
	// before yesterday in every timezone. Slack caches results by query string,
	// so the negated term makes each query new (see sweepQuery).
	query := fmt.Sprintf(`after:%s -"zqlatest%d"`, now.UTC().AddDate(0, 0, -2).Format("2006-01-02"), now.UnixNano())
	page, err := c.searchMessages(ctx, query, 1, "desc")
	if err != nil {
		return nil, err
	}
	return page.Matches, nil
}

// newMessageChannels lists the conversations the hits belong to.
func newMessageChannels(hits []SearchMatch) []string {
	ids := make([]string, 0, len(hits))
	for _, hit := range hits {
		if !slices.Contains(ids, hit.ChannelID) {
			ids = append(ids, hit.ChannelID)
		}
	}
	return ids
}

// recordNewReplies turns the hits that are replies in a conversation into thread
// debt, which syncConversation pays first. An initial walk reads the threads
// itself.
func (cs *ConvState) recordNewReplies(channelID string, hits []SearchMatch) {
	if !cs.Done {
		return
	}
	for _, hit := range hits {
		if hit.ChannelID == channelID && hit.IsReply() {
			cs.RecordPendingThreadTail(hit.RootTS, tsMinusMicro(hit.TS))
		}
	}
}
