package adt

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"
)

// sourceReadBackTimeout bounds the read-back. It runs detached from the
// caller's ctx, whose deadline has often just expired: that is how the PUT's
// answer was lost in the first place.
const sourceReadBackTimeout = 15 * time.Second

const sourceReadBackWarning = "the server dropped the response to the write; the source was read back and matches"

// sourceRequestError marks failures from the PUT itself, excluding preflight and
// mutation gate failures, for which a read-back cannot establish a landed PUT.
type sourceRequestError struct{ error }

func (e *sourceRequestError) Unwrap() error { return e.error }

// sourcePUTSentError is attached only after net/http's WroteRequest callback.
// A CSRF probe or a lock gate failure must never be treated as a landed PUT.
type sourcePUTSentError struct{ error }

func (e *sourcePUTSentError) Unwrap() error { return e.error }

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
	// Only a PUT that net/http finished writing can have landed. Everything
	// else (CSRF fetch, identity pin, context gate, dial) failed before it.
	var sentErr *sourcePUTSentError
	return errors.As(err, &sentErr)
}

// updateSourceWithReadBack confirms an ambiguous PUT without ever resending it.
// The GET remains stateful so it uses the held lock's session. It runs on a
// context detached from ctx's cancellation, with its own short timeout: after
// a DeadlineExceeded on the PUT, ctx itself can no longer carry any request.
func (c *Client) updateSourceWithReadBack(ctx context.Context, sourceURL, source, handle, transport string) (bool, error) {
	err := c.UpdateSource(ctx, sourceURL, source, handle, transport)
	if err == nil || !ambiguousSourcePUT(err) {
		return false, err
	}
	readCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), sourceReadBackTimeout)
	defer cancel()
	resp, readErr := c.transport.Request(readCtx, sourceURL, &RequestOptions{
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
