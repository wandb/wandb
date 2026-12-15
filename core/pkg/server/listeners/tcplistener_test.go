package listeners

import (
	"io"
	"net"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTCPListener_RequiresSecret(t *testing.T) {
	var portInfo PortInfo
	listener, err := makeTCPListener(&portInfo)
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })

	// Sends data on a new connection and returns what the server reads.
	roundTrip := func(sent string) (string, error) {
		go func() {
			client, err := net.Dial("tcp", listener.Addr().String())
			if !assert.NoError(t, err) {
				return
			}
			_, err = client.Write([]byte(sent))
			assert.NoError(t, err)
			assert.NoError(t, client.Close())
		}()

		server, err := listener.Accept()
		require.NoError(t, err)
		defer func() { _ = server.Close() }()
		got, err := io.ReadAll(server)
		return string(got), err
	}

	wrongSecret := strings.Repeat("x", len(portInfo.LocalhostSecret))
	_, err = roundTrip(wrongSecret + "request")
	assert.ErrorContains(t, err, "wrong secret")

	got, err := roundTrip(portInfo.LocalhostSecret + "request")
	require.NoError(t, err)
	assert.Equal(t, "request", got)
}
