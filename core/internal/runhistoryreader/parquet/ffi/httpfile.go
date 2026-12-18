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

	if resp.StatusCode != http.StatusPartialContent && resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("HTTP error: %s", resp.Status)
	}
	if resp.StatusCode == http.StatusOK && offset != 0 {
		return 0, fmt.Errorf("server ignored range request for offset %d", offset)
	}
	if len(dst) == 0 {
		return rangeFileSize(resp)
	}

	n, err := io.ReadFull(resp.Body, dst)
	return int64(n), err
}

func rangeFileSize(resp *http.Response) (int64, error) {
	if resp.StatusCode == http.StatusOK {
		if resp.ContentLength < 0 {
			return 0, errors.New("missing file size in response headers")
		}
		return resp.ContentLength, nil
	}

	// Drain the byte so this connection can be reused.
	if _, err := io.CopyN(io.Discard, resp.Body, 1); err != nil {
		return 0, err
	}
	header := resp.Header.Get("Content-Range")
	_, total, _ := strings.Cut(header, "/")
	size, err := strconv.ParseInt(total, 10, 64)
	if err != nil || size < 0 {
		return 0, fmt.Errorf("invalid Content-Range %q", header)
	}
	return size, nil
}
