package cmd

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"
	mcpserver "go.kenn.io/msgvault/internal/mcp"
)

// addMCPToolsFlag adds the option that publishes part of the tool catalog.
func addMCPToolsFlag(cmd *cobra.Command) {
	cmd.Flags().StringSlice("tools", nil,
		"Publish only these tools: a comma-separated list of tool names and \"core\", the profile for everyday reading, "+
			"search and drafts. search_tools still finds the others. Default: every tool.")
}

// mcpPublishedTools checks --tools before the server opens the archive.
func mcpPublishedTools(cmd *cobra.Command) ([]string, error) {
	if !cmd.Flags().Changed("tools") {
		return nil, nil
	}
	names, err := cmd.Flags().GetStringSlice("tools")
	if err != nil {
		return nil, fmt.Errorf("read --tools: %w", err)
	}
	if len(names) == 0 {
		return nil, errors.New("--tools needs at least one tool name or profile")
	}
	return mcpserver.ResolvePublishedTools(names)
}
