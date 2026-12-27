package mcp

import (
	"context"
	"testing"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.kenn.io/msgvault/internal/mcp/messages"
	"go.kenn.io/msgvault/internal/query/querytest"
)

func TestPublishedTools(t *testing.T) {
	checks := assert.New(t)
	must := require.New(t)
	published, err := ResolvePublishedTools([]string{"core", " stage_deletion"})
	must.NoError(err)
	checks.Subset(published, coreTools)
	for _, name := range coreTools {
		_, err := ResolvePublishedTools([]string{name})
		must.NoError(err, "core names a tool that no catalog has")
	}
	checks.Contains(published, ToolStageDeletion)
	_, err = ResolvePublishedTools([]string{"core", "no_such_tool"})
	must.ErrorContains(err, "no_such_tool")
	published, err = ResolvePublishedTools([]string{messages.ToolGetMessage, ToolQuerySQL})
	must.NoError(err)

	opts := ServeOptions{Engine: &querytest.MockEngine{}, PublishedTools: published}
	names := make([]string, 0, 3)
	for name := range toolsByName(t, rawListTools(t, opts, true)) {
		names = append(names, name)
	}
	// query_sql is selected, but this archive does not offer it.
	checks.ElementsMatch([]string{messages.ToolGetMessage, ToolSearchTools, ToolSkills}, names)

	session := task5ConnectClient(t, opts, true)
	checks.Contains(session.InitializeResult().Instructions, "search_tools finds the others")
	_, err = session.CallTool(context.WithoutCancel(t.Context()), &sdkmcp.CallToolParams{Name: messages.ToolListMessages})
	must.Error(err, "an unpublished tool must not run")

	found := searchToolsResponse(t, opts, true, messages.ToolListMessages, 1)
	must.Len(found.Results, 1)
	checks.Equal(messages.ToolListMessages, found.Results[0].Name)
	checks.Contains(found.Results[0].Description, "NOT PUBLISHED")
	checks.Contains(found.Results[0].Description, "--tools core,list_messages")
	found = searchToolsResponse(t, opts, true, messages.ToolGetMessage, 1)
	checks.NotContains(found.Results[0].Description, "NOT PUBLISHED")
}
