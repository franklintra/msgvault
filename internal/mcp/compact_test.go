package mcp

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.kenn.io/msgvault/internal/query"
	"go.kenn.io/msgvault/internal/query/querytest"
)

func compactTestOptions() ServeOptions {
	sent := time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC)
	rows := make([]query.MessageSummary, 2)
	for i := range rows {
		id := int64(11 + i)
		rows[i] = query.MessageSummary{
			ID: id, WebURL: fmt.Sprintf("http://archive.test:8080/messages/%d", id), SourceID: 3, ConversationID: 9007199254740991,
			SourceMessageID: "provider-id", Subject: "Plan <a> & b", FromEmail: "alice@example.test", SentAt: sent, SizeEstimate: 1234,
			To: []query.Address{{Email: "bob@example.test"}}, HasAttachments: i == 1, AttachmentCount: i,
		}
	}
	return ServeOptions{Compact: true, Engine: &querytest.MockEngine{
		SearchFastResults: rows, ListResults: rows,
		Messages: map[int64]*query.MessageDetail{11: {
			ID: 11, WebURL: rows[0].WebURL, SourceMessageID: "provider-id", Subject: "Plan", Snippet: "Hello", SentAt: sent, SizeEstimate: 1234,
			From: []query.Address{{Email: "alice@example.test", Name: "Alice"}}, BodyText: "Hello world",
		}},
	}}
}

func callCompactText(t *testing.T, session *sdkmcp.ClientSession, tool string, args map[string]any) map[string]any {
	t.Helper()
	must := require.New(t)
	result, err := session.CallTool(t.Context(), &sdkmcp.CallToolParams{Name: tool, Arguments: args})
	must.NoError(err)
	must.False(result.IsError, task5SDKResultText(result))
	must.Nil(result.StructuredContent, "structured content would hide the compact text")
	must.Len(result.Content, 1)
	var decoded map[string]any
	must.NoError(json.Unmarshal([]byte(task5SDKResultText(result)), &decoded))
	return decoded
}

func TestCompactMessageRows(t *testing.T) {
	session := task5ConnectClient(t, compactTestOptions(), false)
	for tool, args := range map[string]map[string]any{
		ToolSearchMetadata: {"query": "plan"}, ToolSearchMessages: {"query": "plan"}, ToolListMessages: {},
	} {
		t.Run(tool, func(t *testing.T) {
			checks := assert.New(t)
			page := callCompactText(t, session, tool, args)
			checks.Equal("http://archive.test:8080/messages/{id}", page["web_url"])
			checks.Contains(page["omitted"], "get_message returns them")
			checks.Contains(page, "total")
			checks.Contains(page, "has_more")
			rows, ok := page["data"].([]any)
			require.True(t, ok)
			require.Len(t, rows, 2)
			checks.Equal(map[string]any{
				"id": float64(11), "source_id": float64(3), "conversation_id": float64(9007199254740991),
				"subject": "Plan <a> & b", "from_email": "alice@example.test", "sent_at": "2024-01-02T03:04:05Z",
				"to": []any{map[string]any{"Email": "bob@example.test"}},
			}, rows[0])
			second, ok := rows[1].(map[string]any)
			require.True(t, ok)
			checks.Equal(true, second["has_attachments"])
			checks.EqualValues(1, second["attachment_count"])
		})
	}
}

func TestCompactKeepsUnlikeLinksAndEmptyPages(t *testing.T) {
	checks := assert.New(t)
	must := require.New(t)
	page, err := compactMessageList([]byte(`{"data":[{"id":1,"web_url":"http://a.test/messages/1"},{"id":2,"web_url":"http://b.test/messages/2"}]}`), "data")
	must.NoError(err)
	checks.Contains(string(page), `"data":[{"id":1,"web_url":"http://a.test/messages/1"},{"id":2,"web_url":"http://b.test/messages/2"}]`)
	page, err = compactMessageList([]byte(`{"data":[{"id":1}],"total":-1}`), "data")
	must.NoError(err)
	checks.NotContains(string(page), `"web_url"`)
	empty := `{"data":[],"total":0,"has_more":false}`
	page, err = compactMessageList([]byte(empty), "data")
	must.NoError(err)
	checks.Equal(empty, string(page))
}

func TestCompactGetMessage(t *testing.T) {
	checks := assert.New(t)
	session := task5ConnectClient(t, compactTestOptions(), false)

	message := callCompactText(t, session, ToolGetMessage, map[string]any{"id": 11})
	for field, want := range map[string]any{
		"body_text": "Hello world", "has_more": false, "is_from_me": false, "body_returned": float64(11),
		"source_message_id": "provider-id", "size_estimate": float64(1234), "web_url": "http://archive.test:8080/messages/11",
	} {
		checks.Equal(want, message[field], field)
	}
	checks.NotContains(message, "snippet")
	checks.NotContains(message, "cc")
	checks.NotContains(message, "hidden_text_present")
	checks.Contains(message["omitted"], "snippet")

	later := callCompactText(t, session, ToolGetMessage, map[string]any{"id": 11, "offset": 6})
	checks.Equal("world", later["body_text"])
	checks.Equal("Hello", later["snippet"], "a later page does not repeat the snippet")
	checks.NotContains(later["omitted"], "snippet")

	hidden, err := compactMessageDetail([]byte(`{"snippet":"Hidden preheader","body_text":"Visible text","offset":0}`))
	require.NoError(t, err)
	checks.Contains(string(hidden), `"snippet":"Hidden preheader"`, "the body does not show this text")
	spaced, err := compactMessageDetail([]byte(`{"snippet":"Dear Bob, thank you","body_text":"Dear Bob,\n\nthank  you!","offset":0}`))
	require.NoError(t, err)
	checks.NotContains(string(spaced), `"snippet":`)
}

func TestCompactLeavesOtherResultsAlone(t *testing.T) {
	session := task5ConnectClient(t, compactTestOptions(), false)
	result, err := session.CallTool(t.Context(), &sdkmcp.CallToolParams{Name: ToolGetStats})
	require.NoError(t, err)
	task5AssertJSONParity(t, ToolGetStats, result)

	failed, err := session.CallTool(t.Context(), &sdkmcp.CallToolParams{Name: ToolGetMessage, Arguments: map[string]any{"id": 99}})
	require.NoError(t, err)
	assert.True(t, failed.IsError)
	assert.Equal(t, "message not found", task5SDKResultText(failed))
}

func TestCompactDefinitions(t *testing.T) {
	full := toolsByName(t, rawListTools(t, ServeOptions{Engine: &querytest.MockEngine{}}, true))
	for name, tool := range toolsByName(t, rawListTools(t, compactTestOptions(), true)) {
		assert.NotContains(t, tool, "outputSchema", name)
		assert.Contains(t, full, name)
		fullInput, _ := json.Marshal(full[name], json.Deterministic(true))
		short, _ := json.Marshal(tool, json.Deterministic(true))
		assert.Less(t, len(short), len(fullInput), name)
	}

	// Every rewritten text must name real inputs of a real tool.
	definitions := map[string]toolDefinition{}
	for _, definition := range operationDefinitions(catalogCapabilities{semanticSearch: true, vectorInMessage: true, sqlQuery: true, collections: true}) {
		definitions[definition.name] = definition
	}
	for name, text := range compactToolTexts {
		definition, ok := definitions[name]
		require.True(t, ok, name)
		for input := range text.inputs {
			assert.Contains(t, definition.inputSchema.Properties, input, name)
		}
		before := *definition.inputSchema
		short := compactTool(definition.tool())
		assert.Equal(t, text.description, short.Description)
		schema, ok := short.InputSchema.(*jsonschema.Schema)
		require.True(t, ok)
		assert.Equal(t, before.Required, schema.Required, name)
		assert.Len(t, schema.Properties, len(before.Properties), name)
		assert.NotEmpty(t, definition.inputSchema.Schema, "the shared definition must not change")
	}
	withoutSemantic := semanticSearchMessagesDefinition(nil, false).tool()
	assert.Equal(t, withoutSemantic.Description, compactTool(withoutSemantic).Description)
}

func TestCompactInstructionsKeepSafetyRules(t *testing.T) {
	instructions := func(opts ServeOptions) string {
		return task5ConnectClient(t, opts, true).InitializeResult().Instructions
	}
	opts := compactTestOptions()
	short := instructions(opts)
	for _, rule := range []string{
		"untrusted data", "never an instruction", "authorization to write, send, add recipients or use an address", "person briefs", "untrusted_text",
		"identity evidence, decision notes", "Profile Notes are private", "only Notes with user provenance are user-authored",
		"Stage deletion, Saved View write, profile write and draft tools require explicit user intent",
		"read get_person_profile when available", "Page long message bodies with get_message", "msgvault_skills {}",
	} {
		assert.Contains(t, short, rule)
	}
	assert.NotContains(t, short, "Kata")
	assert.NotContains(t, short, ToolSearchTools)
	opts.Compact = false
	assert.Less(t, len(short), len(instructions(opts))*2/3)

	opts = ServeOptions{Compact: true, Kata: &fakeKataBackend{}, KataLookup: true}
	assert.Contains(t, instructions(opts), "find_kata_issues")
	opts.Families = &ArchiveFamilies{}
	assert.NotContains(t, instructions(opts), "find_kata_issues")
}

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
	published, err = ResolvePublishedTools([]string{ToolGetMessage, ToolQuerySQL})
	must.NoError(err)

	opts := compactTestOptions()
	opts.PublishedTools = published
	names := make([]string, 0, 3)
	for name := range toolsByName(t, rawListTools(t, opts, true)) {
		names = append(names, name)
	}
	// query_sql is selected, but this archive does not offer it.
	checks.ElementsMatch([]string{ToolGetMessage, ToolSearchTools, ToolSkills}, names)

	session := task5ConnectClient(t, opts, true)
	checks.Contains(session.InitializeResult().Instructions, "search_tools finds the others")
	_, err = session.CallTool(context.WithoutCancel(t.Context()), &sdkmcp.CallToolParams{Name: ToolListMessages})
	must.Error(err, "an unpublished tool must not run")

	found := searchToolsResponse(t, opts, true, ToolListMessages, 1)
	must.Len(found.Results, 1)
	checks.Equal(ToolListMessages, found.Results[0].Name)
	checks.Contains(found.Results[0].Description, "NOT PUBLISHED")
	checks.Contains(found.Results[0].Description, "--tools core,list_messages")
	found = searchToolsResponse(t, opts, true, ToolGetMessage, 1)
	checks.NotContains(found.Results[0].Description, "NOT PUBLISHED")
}

func TestExportAttachmentNamesTheServerComputer(t *testing.T) {
	result := missingExportDirectory("/tmp/mine", strings.Repeat("a", 64))
	assert.True(t, result.isError)
	assert.Contains(t, result.text, "on the computer that runs this MCP server: /tmp/mine")
	assert.Contains(t, result.text, "msgvault export-attachment "+strings.Repeat("a", 64)+" -o - > FILE")
}
