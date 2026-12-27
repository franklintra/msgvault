package mcp

import (
	"fmt"
	"slices"
	"strings"

	"go.kenn.io/msgvault/internal/mcp/messages"
)

// ToolProfileCore names the profile for everyday use in --tools.
const ToolProfileCore = "core"

// Many MCP clients keep every tool name in the model's context, so a session
// can publish part of the catalog. The core profile holds the tools to search
// and read messages, people, meetings and files, to manage drafts and to check
// the state of the archive, plus the tools that their descriptions refer to.
var coreTools = []string{
	messages.ToolSearchMessages, messages.ToolSearchMetadata, messages.ToolSearchMessageBodies, messages.ToolSemanticSearchMessages,
	messages.ToolFindSimilarMessages, messages.ToolSearchByDomains, messages.ToolSearchInMessage, ToolSearchMedia, ToolListMessageCollections,
	messages.ToolGetMessage, messages.ToolListMessages, ToolListThread, ToolExportEML, ToolFindChat, ToolTimeline,
	ToolGetAttachment, ToolExportAttachment, messages.ToolSearchPersonFiles,
	ToolQuerySQL, messages.ToolAggregate, messages.ToolGetStats,
	ToolSearchPeople, ToolGetPersonProfile, ToolGetPersonCard, ToolFindContactCandidates, "list_attribute_definitions", "list_open_loops",
	ToolGetMeetingRecord, ToolGetMeetingContext, ToolListCalendarEvents,
	ToolDraftCompose, ToolDraftReply, ToolDraftForward, ToolDraftGet, ToolDraftEdit, ToolDraftDelete, ToolDraftRecover, ToolDraftSendAs,
	"list_source_status", "get_source_scheduler_status", "get_slack_sync_policy", ToolGetCardDAVSyncStatus, ToolGetEmbeddingStatus,
}

// The guides and the search for unpublished tools stay in every session.
var alwaysPublishedTools = []string{ToolSkills, ToolSearchTools}

// unpublishedToolNote opens the description of a tool that search_tools finds
// but the session cannot call.
func unpublishedToolNote(name string) string {
	return "NOT PUBLISHED in this session, so it cannot be called. The user can add it to --tools in the command of this MCP server (msgvault mcp --tools core," + name + "). "
}

// ResolvePublishedTools expands profiles and rejects names that no catalog has.
// A known tool that this archive or session does not offer is not an error.
func ResolvePublishedTools(names []string) ([]string, error) {
	known := make(map[string]bool)
	for _, summary := range ToolSummaries() {
		known[summary.Name] = true
	}
	published := slices.Clone(alwaysPublishedTools)
	for _, name := range names {
		switch name = strings.TrimSpace(name); {
		case name == ToolProfileCore:
			published = append(published, coreTools...)
		case known[name]:
			published = append(published, name)
		default:
			return nil, fmt.Errorf("unknown MCP tool or profile %q; use %q or a name from msgvault mcp without --tools", name, ToolProfileCore)
		}
	}
	slices.Sort(published)
	return slices.Compact(published), nil
}

// unpublishedTools returns the registered tools that the session must hide.
// An empty selection publishes the whole catalog.
func unpublishedTools(definitions []toolDefinition, published []string) []string {
	if len(published) == 0 {
		return nil
	}
	var hidden []string
	for _, definition := range definitions {
		if !slices.Contains(published, definition.name) {
			hidden = append(hidden, definition.name)
		}
	}
	return hidden
}
