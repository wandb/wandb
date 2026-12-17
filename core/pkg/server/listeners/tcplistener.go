package listeners

import (
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
)

// makeTCPListener starts listening on a localhost socket.
//
// Any local user can connect to a localhost socket, so every connection
// must begin with the secret stored in portInfo. The secret is only written
// to the port file, which other users must not be able to read: the file is
// created with mode 0600, in a directory the client made private.
func makeTCPListener(portInfo *PortInfo) (net.Listener, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf(
			"server/listeners: failed to listen on localhost: %v", err)
	}

	portInfo.LocalhostPort = listener.Addr().(*net.TCPAddr).Port
	portInfo.LocalhostSecret = rand.Text()
	return &secretListener{listener, []byte(portInfo.LocalhostSecret)}, nil
}

// secretListener accepts connections that must begin with a secret.
type secretListener struct {
	net.Listener
	secret []byte
}

func (l *secretListener) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return &secretConn{Conn: conn, secret: l.secret}, nil
}

// secretConn is a connection whose first read consumes and checks the secret.
//
// Reads fail if the secret is wrong, so no request is handled.
type secretConn struct {
	net.Conn
	secret []byte
	once   sync.Once
	err    error
}

func (c *secretConn) Read(b []byte) (int, error) {
	c.once.Do(func() {
		got := make([]byte, len(c.secret))
		if _, err := io.ReadFull(c.Conn, got); err != nil {
			c.err = fmt.Errorf("server/listeners: failed to read secret: %v", err)
		} else if subtle.ConstantTimeCompare(got, c.secret) != 1 {
			c.err = errors.New("server/listeners: wrong secret")
		}
	})
	if c.err != nil {
		return 0, c.err
	}
	return c.Conn.Read(b)
}
