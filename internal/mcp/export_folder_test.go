package mcp

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestExportAttachmentNamesTheServerComputer(t *testing.T) {
	hash := strings.Repeat("a", 64)
	result := missingExportDirectory("/tmp/mine", hash)
	assert.True(t, result.IsError)
	assert.Contains(t, result.Text, "on the computer that runs this MCP server: /tmp/mine")
	assert.Contains(t, result.Text, "msgvault export-attachment "+hash+" -o - > FILE")
}
