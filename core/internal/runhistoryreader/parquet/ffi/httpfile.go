package ffi

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
)

// purego callbacks live for the lifetime of the process, so share one
// across every wrapper and reader.
var httpCallback = sync.OnceValue(func() uintptr {
	return purego.NewCallback(readHTTPRange)
})

var rangeClient = &http.Client{Timeout: 30 * time.Second}

// readHTTPRange matches ReadRange in httpfile.rs. All pointers are borrowed
// from Rust for this call. No Go pointers are returned or stored in Rust.
func readHTTPRange(
	rawURL *byte,
	offset int64,
	dst *byte,
	size int,
	errBuf *byte,
	errSize int,
) int64 {
	n, err := getRange(rangeClient, cByteToGoString(rawURL), offset, unsafe.Slice(dst, size))
	if err != nil {
		copy(unsafe.Slice(errBuf, errSize), err.Error())
		return -1
	}
	return n
}

// getRange fills dst starting at offset. With an empty dst it returns the
// file size using a one-byte GET, since GET-presigned URLs reject HEAD.
func getRange(client *http.Client, rawURL string, offset int64, dst []byte) (int64, error) {
	req, err := http.NewRequest(http.MethodGet, rawURL, http.NoBody)
	if err != nil {
		return 0, errors.New("invalid Parquet URL")
	}
	end := offset + int64(max(1, len(dst))) - 1
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", offset, end))

	resp, err := client.Do(req)
	if err != nil {
		// The URL may include a signature. Only return the transport failure.
		if e, ok := errors.AsType[*url.Error](err); ok {
			return 0, e.Err
		}
		return 0, err
	}
	defer resp.Body.Close()

	size, err := checkRange(resp, offset, end)
	if err != nil {
		return 0, err
	}
	if len(dst) == 0 {
		if size < 0 {
			return 0, errors.New("missing file size in response headers")
		}
		if resp.StatusCode == http.StatusPartialContent {
			// Drain the probe byte so this connection can be reused.
			_, err = io.CopyN(io.Discard, resp.Body, 1)
		}
		return size, err
	}

	n, err := io.ReadFull(resp.Body, dst)
	return int64(n), err
}

// checkRange verifies the response starts at the requested offset and returns
// the size of the entire file, or -1 when the server omits it.
func checkRange(resp *http.Response, offset, end int64) (int64, error) {
	switch resp.StatusCode {
	case http.StatusOK:
		if offset != 0 {
			return 0, fmt.Errorf("server ignored range request for offset %d", offset)
		}
		return resp.ContentLength, nil
	case http.StatusPartialContent:
		// A full buffer from the wrong range would corrupt the Parquet data.
		bounds, total, ok := strings.Cut(resp.Header.Get("Content-Range"), "/")
		if !ok || !strings.EqualFold(bounds, fmt.Sprintf("bytes %d-%d", offset, end)) {
			return 0, errors.New("unexpected Content-Range in Parquet response")
		}
		if total == "*" {
			return -1, nil
		}
		size, err := strconv.ParseInt(total, 10, 64)
		if err != nil || size <= end {
			return 0, errors.New("invalid file size in Content-Range")
		}
		return size, nil
	default:
		return 0, fmt.Errorf("HTTP error: %s", resp.Status)
	}
}
