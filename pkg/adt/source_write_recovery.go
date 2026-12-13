package adt

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
)

const sourceReadBackWarning = "the server dropped the response to the write; the source was read back and matches"

// sourceRequestError marks failures from the PUT itself, excluding preflight and
// mutation gate failures, for which a read-back cannot establish a landed PUT.
type sourceRequestError struct{ error }

func (e *sourceRequestError) Unwrap() error { return e.error }

func ambiguousSourcePUT(err error) bool {
	var requestErr *sourceRequestError
	if !errors.As(err, &requestErr) || errors.Is(err, context.Canceled) {
		return false
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return false
	}
	var opErr *net.OpError
	if errors.As(err, &opErr) && opErr.Op == "dial" {
		return false
	}
	var urlErr *url.Error
	return errors.As(err, &urlErr) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || strings.Contains(err.Error(), "reading response body")
}

// updateSourceWithReadBack confirms an ambiguous PUT without ever resending it.
// The GET remains stateful so it uses the held lock's session.
func (c *Client) updateSourceWithReadBack(ctx context.Context, sourceURL, source, handle, transport string) (bool, error) {
	err := c.UpdateSource(ctx, sourceURL, source, handle, transport)
	if err == nil || !ambiguousSourcePUT(err) {
		return false, err
	}
	resp, readErr := c.transport.Request(ctx, sourceURL, &RequestOptions{
		Method: http.MethodGet, Accept: "text/plain", Stateful: true,
	})
	if readErr != nil {
		return false, fmt.Errorf("%w; read-back failed: %v", err, readErr)
	}
	if normalizeLineEndings(string(resp.Body)) != normalizeLineEndings(source) {
		return false, fmt.Errorf("%w; read-back source did not match the attempted write", err)
	}
	return true, nil
}

func (c *Client) updateSourceAndRecord(ctx context.Context, sourceURL, source, handle, transport string, recovered *bool) error {
	confirmed, err := c.updateSourceWithReadBack(ctx, sourceURL, source, handle, transport)
	if confirmed {
		*recovered = true
	}
	return err
}
