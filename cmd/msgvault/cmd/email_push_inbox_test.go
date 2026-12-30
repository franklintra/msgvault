package cmd

import (
	"testing"

	imapapi "github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.kenn.io/msgvault/internal/testutil"
)

func TestEmailPushInboxOnlyArchivesInboxAndLeavesStateToFullSync(t *testing.T) {
	assert, require := assert.New(t), require.New(t)
	addr, user := testutil.StartIMAPMemServer(t, map[string]int{"INBOX": 1, "Projects": 1})
	st, src, cfg, ctx := scheduledIMAPSyncFixture(t, addr)
	cfg.EmailPush.IMAPSourceIDs = []int64{src.ID}
	cfg.EmailPush.IMAPInboxOnlySourceIDs = []int64{src.ID}
	hint := func() int64 {
		t.Helper()
		summary, err := runEmailPushSource(ctx, src, st, invocationFromContext(ctx), nil)
		require.NoError(err)
		require.Zero(summary.Errors)
		return summary.MessagesAdded
	}
	full := func() int64 {
		t.Helper()
		summary, err := runScheduledIMAPSync(ctx, src, st, invocationFromContext(ctx))
		require.NoError(err)
		require.Zero(summary.Errors)
		return summary.MessagesAdded
	}

	assert.Equal(int64(2), hint(), "without a saved baseline a hint syncs every folder")
	baseline, err := st.GetIMAPFolderStates(src.ID)
	require.NoError(err)
	require.Len(baseline, 2)

	testutil.AppendIMAPMessageWithMessageID(t, user, "INBOX", "moved@example.com")
	testutil.AppendIMAPMessageWithMessageID(t, user, "INBOX", "stays@example.com")
	testutil.AppendIMAPMessageWithMessageID(t, user, "Projects", "filed@example.com")
	assert.Equal(int64(2), hint(), "a hint archives INBOX alone")
	assert.Zero(hint(), "a second hint adds nothing")
	after, err := st.GetIMAPFolderStates(src.ID)
	require.NoError(err)
	assert.Equal(baseline, after, "a hint must not move a folder cursor")
	assert.Equal(2, imapMembershipRowCount(t, st, src.ID))

	// The user files one of the new messages before the next full sync.
	mover, err := imapclient.DialInsecure(addr, nil)
	require.NoError(err)
	t.Cleanup(func() { _ = mover.Close() })
	require.NoError(mover.Login(testutil.IMAPTestUsername, testutil.IMAPTestPassword).Wait())
	_, err = mover.Select("INBOX", nil).Wait()
	require.NoError(err)
	_, err = mover.Move(imapapi.UIDSetNum(2), "Projects").Wait()
	require.NoError(err)

	assert.Equal(int64(1), full(), "the full sync adds only the filed message")
	assert.Equal(5, imapMembershipRowCount(t, st, src.ID))
	assert.Zero(imapTombstonedMessageCount(t, st, src.ID), "a moved message is still on the server")
	id, err := st.GetMessageIDByRFC822ID(t.Context(), src.ID, "<moved@example.com>")
	require.NoError(err)
	require.Positive(id)
	message, err := st.GetMessage(id)
	require.NoError(err)
	assert.Equal([]string{"Projects"}, message.Labels)
	assert.Zero(full())
}

func TestEmailPushWithoutInboxOnlySyncsEveryFolder(t *testing.T) {
	require := require.New(t)
	addr, user := testutil.StartIMAPMemServer(t, map[string]int{"INBOX": 1, "Projects": 0})
	st, src, cfg, ctx := scheduledIMAPSyncFixture(t, addr)
	cfg.EmailPush.IMAPSourceIDs = []int64{src.ID}
	_, err := runScheduledIMAPSync(ctx, src, st, invocationFromContext(ctx))
	require.NoError(err)
	testutil.AppendIMAPMessageWithMessageID(t, user, "Projects", "filed@example.com")
	summary, err := runEmailPushSource(ctx, src, st, invocationFromContext(ctx), nil)
	require.NoError(err)
	assert.Equal(t, int64(1), summary.MessagesAdded)
}
