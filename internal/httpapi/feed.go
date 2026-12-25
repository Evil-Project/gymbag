package httpapi

import (
	"fmt"
	"io"
	"net/http"
)

// ReadFeed reads a complete rules or IP feed after the caller handles 304.
// A valid prefix of a partial response must never replace a working policy.
// The caller closes resp.Body.
func ReadFeed(resp *http.Response, limit int64) ([]byte, error) {
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d %s", resp.StatusCode, http.StatusText(resp.StatusCode))
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > limit {
		return nil, fmt.Errorf("feed exceeds %d bytes", limit)
	}
	return raw, nil
}
