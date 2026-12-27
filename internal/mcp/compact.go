package mcp

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"slices"
	"strings"
	"unicode"

	"github.com/google/jsonschema-go/jsonschema"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

// Compact mode makes the same catalog cost a model less context. It rewrites
// what leaves the server and nothing else, so handlers, argument validation and
// sessions without the option do not change:
//
//   - message results lose empty fields, repeated links and provider IDs, and
//     say so in "omitted";
//   - the longest descriptions are replaced by shorter ones (compact_text.go);
//   - these message results are text only and no tool has an output schema,
//     because a client that gets structured content shows or validates that
//     instead. Other results keep both forms, which hold the same data.

const (
	compactRowsOmitted = "empty fields, flags and counts that are false or 0, and source_message_id, source_conversation_id, size_estimate (get_message returns them)"
	compactBodyOmitted = "empty fields and flags that are false"
	compactSnippetNote = ", and snippet (body_text contains it)"
)

// messageRows names the list of messages in the results of the message tools.
var messageRows = map[string]string{
	ToolSearchMessages: "data", ToolSearchMetadata: "data", ToolSearchMessageBodies: "data",
	ToolSemanticSearchMessages: "data", ToolListMessages: "data", ToolSearchByDomains: "data",
	ToolFindSimilarMessages: "messages", ToolListThread: "messages",
}

var (
	// Only these are left out when false or 0. Any other false can be news.
	quietMessageFlags = []string{"has_attachments", "attachment_count", "hidden_text_present", "has_raw", "matches_truncated", "HasThumbnail"}
	hiddenRowFields   = []string{"source_message_id", "source_conversation_id", "size_estimate"}
	// The lists inside a message whose entries repeat empty fields.
	compactMessageLists = []string{"from", "to", "cc", "bcc", "attachments"}
)

// compactServerInstructions names the Kata tools only where a session has them.
func compactServerInstructions(opts ServeOptions) string {
	const findKataIssues = "find_kata_issues"
	instructions := compactInstructions
	if opts.KataLookup && opts.Families.allows(findKataIssues) &&
		(len(opts.PublishedTools) == 0 || slices.Contains(opts.PublishedTools, findKataIssues)) {
		instructions += " " + decisionMemoryInstructions
	}
	return instructions + " " + bundledSkills().Instructions()
}

func compactMiddleware(next sdkmcp.MethodHandler) sdkmcp.MethodHandler {
	return func(ctx context.Context, method string, req sdkmcp.Request) (sdkmcp.Result, error) {
		result, err := next(ctx, method, req)
		if err != nil {
			return result, err
		}
		switch typed := result.(type) {
		case *sdkmcp.ListToolsResult:
			// The listed tools belong to the server: change copies.
			typed.Tools = slices.Clone(typed.Tools)
			for i, tool := range typed.Tools {
				typed.Tools[i] = compactTool(tool)
			}
		case *sdkmcp.CallToolResult:
			if call, ok := req.(*sdkmcp.CallToolRequest); ok && call.Params != nil {
				compactCallResult(call.Params.Name, typed)
			}
		}
		return result, nil
	}
}

func compactTool(tool *sdkmcp.Tool) *sdkmcp.Tool {
	short := *tool
	short.OutputSchema = nil
	input, ok := tool.InputSchema.(*jsonschema.Schema)
	if !ok {
		return &short
	}
	schema := *input
	schema.Schema = ""
	schema.Properties = make(map[string]*jsonschema.Schema, len(input.Properties))
	text, rewritten := compactToolTexts[tool.Name]
	if _, exists := input.Properties[toolArgMode]; text.needsMode && !exists {
		rewritten = false
	}
	for name, property := range input.Properties {
		copied := *property
		if copied.Maximum != nil && *copied.Maximum == maxJSONSafeInteger {
			copied.Maximum = nil
		}
		if rewritten {
			if description, ok := text.inputs[name]; ok {
				copied.Description = description
			} else if description, ok := compactInputTexts[name]; ok {
				copied.Description = description
			}
		}
		schema.Properties[name] = &copied
	}
	if rewritten {
		short.Description = text.description
	}
	short.InputSchema = &schema
	return &short
}

// compactCallResult leaves errors, embedded files and unexpected shapes alone.
func compactCallResult(tool string, result *sdkmcp.CallToolResult) {
	rows, list := messageRows[tool]
	if (!list && tool != ToolGetMessage) || result.IsError || result.StructuredContent == nil || len(result.Content) != 1 {
		return
	}
	text, ok := result.Content[0].(*sdkmcp.TextContent)
	if !ok {
		return
	}
	raw, err := json.Marshal(result.StructuredContent)
	if err != nil {
		return
	}
	var compacted jsontext.Value
	if list {
		compacted, err = compactMessageList(raw, rows)
	} else {
		compacted, err = compactMessageDetail(raw)
	}
	if err != nil {
		return
	}
	result.Content = []sdkmcp.Content{&sdkmcp.TextContent{Text: string(compacted), Annotations: text.Annotations}}
	result.StructuredContent = nil
}

func compactMessageDetail(raw jsontext.Value) (jsontext.Value, error) {
	message, err := decodeMembers(raw)
	if err != nil {
		return nil, err
	}
	omitted := compactBodyOmitted
	if repeatsSnippet(message) {
		message = message.without("snippet")
		omitted += compactSnippetNote
	}
	message, err = compactMessage(message)
	if err != nil {
		return nil, err
	}
	return encodeMembers(append(message, member{"omitted", quoted(omitted)})), nil
}

// repeatsSnippet reports whether this page of the body holds the snippet. It
// compares letters and digits only, because spacing often differs. A snippet
// can also come from hidden or HTML-only text, which body_text does not show.
func repeatsSnippet(message members) bool {
	var snippet, body string
	if json.Unmarshal(message.get("snippet"), &snippet) != nil || json.Unmarshal(message.get("body_text"), &body) != nil {
		return false
	}
	words := func(text string) string {
		return strings.Map(func(r rune) rune {
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				return r
			}
			return -1
		}, text)
	}
	snippet = words(snippet)
	return snippet != "" && strings.Contains(words(body), snippet)
}

func compactMessageList(raw jsontext.Value, rowsName string) (jsontext.Value, error) {
	page, err := decodeMembers(raw)
	if err != nil {
		return nil, err
	}
	var rows []jsontext.Value
	if err := json.Unmarshal(page.get(rowsName), &rows); err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return raw, nil
	}
	messages := make([]members, len(rows))
	for i, row := range rows {
		message, err := decodeMembers(row)
		if err != nil {
			return nil, err
		}
		if messages[i], err = compactMessage(message.without(hiddenRowFields...)); err != nil {
			return nil, err
		}
	}
	// The notes come first: a client can cut the end of a long result.
	result := members{{"omitted", quoted(compactRowsOmitted)}}
	if link := sharedWebURL(messages); link != "" {
		result = append(result, member{"web_url", quoted(link)})
		for i := range messages {
			messages[i] = messages[i].without("web_url")
		}
	}
	for i := range messages {
		rows[i] = encodeMembers(messages[i])
	}
	for _, field := range page {
		if field.name == rowsName {
			field.value = encodeList(rows)
		}
		result = append(result, field)
	}
	return encodeMembers(result), nil
}

func compactMessage(message members) (members, error) {
	compacted := make(members, 0, len(message))
	for _, field := range message {
		if slices.Contains(compactMessageLists, field.name) && field.value.Kind() == '[' {
			var entries []jsontext.Value
			if err := json.Unmarshal(field.value, &entries); err != nil {
				return nil, err
			}
			for i, entry := range entries {
				if entry.Kind() != '{' {
					continue
				}
				nested, err := decodeMembers(entry)
				if err != nil {
					return nil, err
				}
				entries[i] = encodeMembers(slices.DeleteFunc(nested, quietField))
			}
			field.value = encodeList(entries)
		}
		if !quietField(field) {
			compacted = append(compacted, field)
		}
	}
	return compacted, nil
}

func quietField(field member) bool {
	if emptyValue(field.value) {
		return true
	}
	value := string(field.value)
	return slices.Contains(quietMessageFlags, field.name) && (value == "false" || value == "0")
}

func emptyValue(value jsontext.Value) bool {
	switch string(value) {
	case "", "null", `""`, "[]", "{}":
		return true
	}
	return false
}

// sharedWebURL returns the one link pattern of all rows, with {id} in place of
// the message ID, or "" when the rows do not share one.
func sharedWebURL(messages []members) string {
	shared := ""
	for _, message := range messages {
		var link string
		if err := json.Unmarshal(message.get("web_url"), &link); err != nil {
			return ""
		}
		base, ok := strings.CutSuffix(link, "/"+string(message.get("id")))
		if !ok || base == "" || shared != "" && shared != base {
			return ""
		}
		shared = base
	}
	return shared + "/{id}"
}

// members keeps the fields of a JSON object in order, with their exact values.
type members []member

type member struct {
	name  string
	value jsontext.Value
}

func (m members) get(name string) jsontext.Value {
	for _, field := range m {
		if field.name == name {
			return field.value
		}
	}
	return nil
}

func (m members) without(names ...string) members {
	return slices.DeleteFunc(m, func(field member) bool { return slices.Contains(names, field.name) })
}

func decodeMembers(object jsontext.Value) (members, error) {
	decoder := jsontext.NewDecoder(bytes.NewReader(object))
	if _, err := decoder.ReadToken(); err != nil {
		return nil, err
	}
	var fields members
	for decoder.PeekKind() == '"' {
		name, err := decoder.ReadToken()
		if err != nil {
			return nil, err
		}
		key := name.String()
		value, err := decoder.ReadValue()
		if err != nil {
			return nil, err
		}
		fields = append(fields, member{key, value.Clone()})
	}
	_, err := decoder.ReadToken()
	return fields, err
}

func encodeMembers(fields members) jsontext.Value {
	encoded := []byte{'{'}
	for i, field := range fields {
		if i > 0 {
			encoded = append(encoded, ',')
		}
		encoded = append(append(encoded, quoted(field.name)...), ':')
		encoded = append(encoded, field.value...)
	}
	return append(encoded, '}')
}

func encodeList(values []jsontext.Value) jsontext.Value {
	encoded := []byte{'['}
	for i, value := range values {
		if i > 0 {
			encoded = append(encoded, ',')
		}
		encoded = append(encoded, value...)
	}
	return append(encoded, ']')
}

func quoted(text string) jsontext.Value {
	encoded, _ := jsontext.AppendQuote(nil, text)
	return encoded
}
