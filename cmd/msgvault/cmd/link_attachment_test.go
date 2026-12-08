package cmd

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.kenn.io/msgvault/internal/daemonclient"
)

type fakeAttachmentLinker struct {
	supported bool
	gotID     int64
	got       daemonclient.AttachmentExternalLink
}

func (f *fakeAttachmentLinker) SupportsAPISchemaVersion(context.Context, string) (bool, error) {
	return f.supported, nil
}

func (f *fakeAttachmentLinker) LinkAttachmentExternal(_ context.Context, id int64, link daemonclient.AttachmentExternalLink) (*daemonclient.AttachmentExternalLinkResult, error) {
	f.gotID, f.got = id, link
	return &daemonclient.AttachmentExternalLinkResult{
		AttachmentID: id, URL: link.URL, Provider: link.Provider, ExternalID: link.ExternalID,
		LinkedAt: time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC), ThumbnailHash: "abc",
	}, nil
}

func runLinkAttachment(t *testing.T, backend attachmentLinkBackend, args ...string) (string, error) {
	t.Helper()
	cmd := newLinkAttachmentCommand(backend)
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs(args)
	err := cmd.ExecuteContext(t.Context())
	return out.String(), err
}

func TestLinkAttachmentCommand(t *testing.T) {
	thumbnail := filepath.Join(t.TempDir(), "thumb.jpg")
	require.NoError(t, os.WriteFile(thumbnail, []byte("image bytes"), 0o600))

	t.Run("sends the link and thumbnail", func(t *testing.T) {
		backend := &fakeAttachmentLinker{supported: true}
		out, err := runLinkAttachment(t, backend, "42", "--url", "https://photos.example.org/photos/a1",
			"--provider", "immich", "--external-id", "a1", "--thumbnail", thumbnail, "--json")
		require.NoError(t, err)
		assert.Equal(t, int64(42), backend.gotID)
		assert.Equal(t, daemonclient.AttachmentExternalLink{
			URL: "https://photos.example.org/photos/a1", Provider: "immich", ExternalID: "a1", Thumbnail: []byte("image bytes"),
		}, backend.got)
		var printed daemonclient.AttachmentExternalLinkResult
		require.NoError(t, json.Unmarshal([]byte(out), &printed))
		assert.Equal(t, "abc", printed.ThumbnailHash)
	})

	for _, tc := range []struct {
		name    string
		backend *fakeAttachmentLinker
		args    []string
		want    string
	}{
		{"old daemon", &fakeAttachmentLinker{}, []string{"42", "--url", "https://example.org/a"}, "too old"},
		{"missing url", &fakeAttachmentLinker{supported: true}, []string{"42"}, "--url is required"},
		{"bad id", &fakeAttachmentLinker{supported: true}, []string{"x", "--url", "https://example.org/a"}, "positive integer"},
		{"missing thumbnail", &fakeAttachmentLinker{supported: true}, []string{"42", "--url", "https://example.org/a", "--thumbnail", filepath.Join(t.TempDir(), "none.jpg")}, "read thumbnail"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := runLinkAttachment(t, tc.backend, tc.args...)
			require.ErrorContains(t, err, tc.want)
			assert.Zero(t, tc.backend.gotID, "nothing is sent")
		})
	}
}
