package cmd

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"

	"github.com/spf13/cobra"
	"go.kenn.io/msgvault/internal/daemonclient"
	"go.kenn.io/msgvault/internal/mediathumb"
	"go.kenn.io/msgvault/internal/textutil"
)

// linkAttachmentMinAPISchemaVersion is the first daemon with attachment links.
const linkAttachmentMinAPISchemaVersion = "5.122.1"

type attachmentLinkBackend interface {
	SupportsAPISchemaVersion(ctx context.Context, version string) (bool, error)
	LinkAttachmentExternal(ctx context.Context, id int64, link daemonclient.AttachmentExternalLink) (*daemonclient.AttachmentExternalLinkResult, error)
}

func newLinkAttachmentCommand(backend attachmentLinkBackend) *cobra.Command {
	var link daemonclient.AttachmentExternalLink
	var thumbnailPath string
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "link-attachment <attachment-id>",
		Short: "Link an attachment to a copy held in another system",
		Long: `Record the URL that opens a copy of an attachment's media in another system,
such as a photo library, and optionally a thumbnail image. The Web UI shows the
thumbnail in the message and opens the URL when it is clicked.

--thumbnail takes a JPEG, PNG, GIF or WebP file; msgvault stores it as a JPEG of
at most 400 pixels and 40 KiB. Without --thumbnail the current thumbnail stays.
Linking again replaces the URL.`,
		// Media matchers call this command; root help has no room left in its
		// size budget, so it is listed in docs/cli-reference.md instead.
		Hidden: true,
		Args:   cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := strconv.ParseInt(args[0], 10, 64)
			if err != nil || id <= 0 {
				return errors.New("attachment ID must be a positive integer")
			}
			if link.URL == "" {
				return errors.New("--url is required")
			}
			if thumbnailPath != "" {
				file, err := os.Open(thumbnailPath)
				if err != nil {
					return fmt.Errorf("read thumbnail: %w", err)
				}
				link.Thumbnail, err = io.ReadAll(io.LimitReader(file, mediathumb.MaxInputBytes+1))
				_ = file.Close()
				if err != nil {
					return fmt.Errorf("read thumbnail: %w", err)
				}
				if len(link.Thumbnail) > mediathumb.MaxInputBytes {
					return fmt.Errorf("thumbnail is larger than %d bytes", mediathumb.MaxInputBytes)
				}
			}
			client := backend
			if client == nil {
				st, _, err := OpenHTTPStore(cmd.Context())
				if err != nil {
					return err
				}
				defer func() { _ = st.Close() }()
				client = st
			}
			supported, err := client.SupportsAPISchemaVersion(cmd.Context(), linkAttachmentMinAPISchemaVersion)
			if err != nil {
				return fmt.Errorf("check daemon attachment link support: %w", err)
			}
			if !supported {
				return fmt.Errorf("this daemon is too old for attachment links; upgrade it to API schema %s or newer", linkAttachmentMinAPISchemaVersion)
			}
			result, err := client.LinkAttachmentExternal(cmd.Context(), id, link)
			if err != nil {
				return err
			}
			if asJSON {
				data, err := json.Marshal(result)
				if err != nil {
					return err
				}
				_, err = fmt.Fprintln(cmd.OutOrStdout(), string(data))
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Linked attachment %d to %s\n", result.AttachmentID, textutil.SanitizeTerminal(result.URL))
			return err
		},
	}
	cmd.Flags().StringVar(&link.URL, "url", "", "HTTP or HTTPS URL that opens the copy (required)")
	cmd.Flags().StringVar(&link.Provider, "provider", "", "Lowercase name of the system that holds the copy, such as immich")
	cmd.Flags().StringVar(&link.ExternalID, "external-id", "", "The copy's ID in that system")
	cmd.Flags().StringVar(&thumbnailPath, "thumbnail", "", "Image file to store as the attachment's thumbnail")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Print the stored link as JSON")
	return cmd
}

func init() { rootCmd.AddCommand(newLinkAttachmentCommand(nil)) }
