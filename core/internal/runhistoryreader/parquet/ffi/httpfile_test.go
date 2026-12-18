package ffi

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGetRangePresignedURL(t *testing.T) {
	data := []byte("0123456789")
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Some storage providers sign only GET and reject HEAD.
		assert.Equal(t, http.MethodGet, r.Method)
		assert.Equal(t, "token=a%2Fb", r.URL.RawQuery)
		assert.Contains(t, []string{"bytes=0-0", "bytes=3-6"}, r.Header.Get("Range"))
		http.ServeContent(w, r, "test.parquet", time.Time{}, bytes.NewReader(data))
	}))
	defer server.Close()

	url := server.URL + "?token=a%2Fb"
	size, err := getRange(server.Client(), url, 0, nil)
	require.NoError(t, err)
	assert.Equal(t, int64(len(data)), size)

	dst := make([]byte, 4)
	n, err := getRange(server.Client(), url, 3, dst)
	require.NoError(t, err)
	assert.Equal(t, int64(4), n)
	assert.Equal(t, "3456", string(dst))
}

func TestGetRangeServerIgnoresRange(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("0123456789"))
	}))
	defer server.Close()

	size, err := getRange(server.Client(), server.URL, 0, nil)
	require.NoError(t, err)
	assert.Equal(t, int64(10), size)

	dst := make([]byte, 4)
	_, err = getRange(server.Client(), server.URL, 0, dst)
	require.NoError(t, err)
	assert.Equal(t, "0123", string(dst))

	url := append([]byte(server.URL), 0)
	var message [64]byte
	n := readHTTPRange(&url[0], 3, &dst[0], len(dst), &message[0], len(message))
	require.Equal(t, int64(-1), n)
	assert.Contains(t, cByteToGoString(&message[0]), "server ignored range request")
}
