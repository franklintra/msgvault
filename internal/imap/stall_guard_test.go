package imap

import (
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func stallGuardPair(t *testing.T) (*stallGuardConn, net.Conn) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer func() { _ = listener.Close() }()
	client, err := net.Dial("tcp", listener.Addr().String())
	require.NoError(t, err)
	server, err := listener.Accept()
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close(); _ = server.Close() })
	return newStallGuardConn(client), server
}

func TestStallGuardEndsReadFromSilentPeer(t *testing.T) {
	guard, _ := stallGuardPair(t)
	guard.reply, guard.quiet = 50*time.Millisecond, time.Hour
	require.NoError(t, guard.SetReadDeadline(time.Time{}))
	_, err := guard.Write([]byte("A1 SEARCH ALL\r\n"))
	require.NoError(t, err)

	_, err = guard.Read(make([]byte, 16))

	var netErr net.Error
	require.ErrorAs(t, err, &netErr)
	assert.True(t, netErr.Timeout())
	assert.True(t, isRetryableTransportError(err), "a stall must take the reconnect path")
}

func TestStallGuardEndsReadAfterQuietPeriod(t *testing.T) {
	guard, _ := stallGuardPair(t)
	guard.reply, guard.quiet = time.Hour, 50*time.Millisecond
	require.NoError(t, guard.SetReadDeadline(time.Time{}))

	_, err := guard.Read(make([]byte, 16))

	var netErr net.Error
	require.ErrorAs(t, err, &netErr)
	assert.True(t, netErr.Timeout())
}

func TestStallGuardKeepsLibraryDeadline(t *testing.T) {
	guard, server := stallGuardPair(t)
	guard.reply, guard.quiet = time.Millisecond, time.Millisecond
	require.NoError(t, guard.SetReadDeadline(time.Now().Add(5*time.Second)))
	_, err := guard.Write([]byte("x"))
	require.NoError(t, err)
	time.AfterFunc(100*time.Millisecond, func() { _, _ = server.Write([]byte("ok")) })

	n, err := guard.Read(make([]byte, 16))

	require.NoError(t, err)
	assert.Equal(t, 2, n)
}
