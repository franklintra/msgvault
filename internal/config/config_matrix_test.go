package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoadMatrixConfig(t *testing.T) {
	assert := assert.New(t)
	require := require.New(t)
	dir := t.TempDir()
	t.Setenv("MSGVAULT_HOME", dir)
	path := filepath.Join(dir, "config.toml")
	require.NoError(os.WriteFile(path, []byte(`[matrix]
enabled = true
schedule = "*/30 * * * *"
rooms = ["!included:example.org"]
exclude_rooms = ["!excluded:example.org"]
max_media_mb = 12
[matrix.accounts_config."@archive:example.org"]
max_media_mb = 11
`), 0o600))
	cfg, err := Load(path, "")
	require.NoError(err)
	assert.True(cfg.Matrix.Enabled)
	assert.Equal([]string{"!included:example.org"}, cfg.Matrix.Rooms)
	assert.Equal([]string{"!excluded:example.org"}, cfg.Matrix.ExcludeRooms)
	assert.Equal(int64(12<<20), cfg.Matrix.MediaPolicy("").MaxBytes)
	assert.Equal(int64(11<<20), cfg.Matrix.MediaPolicy("@archive:example.org").MaxBytes)
}

func TestWhatsAppBridgeMediaPolicy(t *testing.T) {
	tests := []struct {
		name      string
		toml      string
		wantTypes []string
		wantBytes int64
		wantErr   string
	}{
		{name: "defaults keep documents up to 50 MiB", wantTypes: []string{"document"}, wantBytes: 50 << 20},
		{
			name:      "listed types and cap replace the defaults",
			toml:      "whatsapp_bridge_media_types = [\"document\", \"voice_note\"]\nwhatsapp_bridge_max_media_mb = 8\n",
			wantTypes: []string{"document", "voice_note"}, wantBytes: 8 << 20,
		},
		{name: "empty list downloads nothing", toml: "whatsapp_bridge_media_types = []\n", wantTypes: []string{}, wantBytes: 50 << 20},
		{name: "unknown type is refused", toml: "whatsapp_bridge_media_types = [\"photo\"]\n", wantErr: "whatsapp_bridge_media_types"},
		{name: "negative cap is refused", toml: "whatsapp_bridge_max_media_mb = -1\n", wantErr: "whatsapp_bridge_max_media_mb"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("MSGVAULT_HOME", dir)
			path := filepath.Join(dir, "config.toml")
			require.NoError(t, os.WriteFile(path, []byte("[matrix]\nmax_media_mb = 12\n"+tt.toml), 0o600))
			cfg, err := Load(path, "")
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			policy := cfg.Matrix.WhatsAppBridgeMediaPolicy("@archive:example.org")
			assert.Equal(t, tt.wantTypes, policy.MediaTypes)
			assert.Equal(t, tt.wantBytes, policy.MaxBytes)
			assert.Zero(t, policy.MaxParticipants, "bridged groups report no member count")
			assert.Equal(t, int64(12<<20), cfg.Matrix.MediaPolicy("").MaxBytes, "Matrix rooms keep their own cap")
		})
	}
}
