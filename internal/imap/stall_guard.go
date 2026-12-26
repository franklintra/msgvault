package imap

import (
	"net"
	"sync"
	"time"
)

const (
	// replyStallTimeout bounds the silence after a command was sent.
	replyStallTimeout = 3 * time.Minute
	// quietStallTimeout bounds the silence after any other response. It is
	// longer because the caller may be storing a batch between two commands.
	quietStallTimeout = 10 * time.Minute
)

// stallGuardConn ends a read that would otherwise wait forever. The IMAP
// library clears the read deadline between responses, so a peer that stays
// connected but goes silent (a tunnel to a sleeping computer, for example)
// would hold the sync, and the daemon's only job slot, without limit. The
// timeout is a transport error, so the usual reconnect and retry apply.
//
// An IDLE connection is silent by design and must not use the guard.
type stallGuardConn struct {
	net.Conn

	reply, quiet time.Duration

	mu        sync.Mutex
	unbounded bool // the library asked for no read deadline
}

func newStallGuardConn(conn net.Conn) *stallGuardConn {
	return &stallGuardConn{Conn: conn, reply: replyStallTimeout, quiet: quietStallTimeout, unbounded: true}
}

func (c *stallGuardConn) SetReadDeadline(t time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.unbounded = t.IsZero()
	if c.unbounded {
		t = time.Now().Add(c.quiet)
	}
	return c.Conn.SetReadDeadline(t) //nolint:wrapcheck // net.Conn errors retain their typed transport cause
}

func (c *stallGuardConn) Write(p []byte) (int, error) {
	c.mu.Lock()
	if c.unbounded {
		_ = c.Conn.SetReadDeadline(time.Now().Add(c.reply))
	}
	c.mu.Unlock()
	return c.Conn.Write(p) //nolint:wrapcheck // net.Conn errors retain their typed transport cause
}
