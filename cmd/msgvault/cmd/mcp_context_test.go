package cmd

import (
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMCPPublishedTools(t *testing.T) {
	parse := func(args ...string) ([]string, error) {
		cmd := &cobra.Command{Use: "mcp"}
		addMCPContextFlags(cmd)
		require.NoError(t, cmd.ParseFlags(args))
		return mcpPublishedTools(cmd)
	}
	tools, err := parse()
	require.NoError(t, err)
	assert.Empty(t, tools, "without --tools the whole catalog is published")
	tools, err = parse("--tools", "core,stage_deletion")
	require.NoError(t, err)
	assert.Contains(t, tools, "get_message")
	assert.Contains(t, tools, "stage_deletion")
	assert.Contains(t, tools, "search_tools")
	_, err = parse("--tools", "get_mesage")
	require.ErrorContains(t, err, "get_mesage")
	_, err = parse("--tools", "")
	require.Error(t, err)
}
