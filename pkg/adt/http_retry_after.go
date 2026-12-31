package adt

import (
	"net/http"
	"strconv"
	"strings"
	"time"
)

// maxRetryAfter is the longest wait a server may ask for. A longer one is left
// to the caller, who sees the refusal at once.
const maxRetryAfter = time.Minute

// doRetryAfter is do, and sends the request once more when the server refused
// it and said when to come back.
func (t *Transport) doRetryAfter(req *http.Request) (*http.Response, error) {
	// Taken before the first send, which may add cookies to req.
	again := req.Clone(req.Context())
	resp, err := t.do(req)
	if err != nil {
		return nil, err
	}
	wait, ok := retryAfter(req.Method, resp, time.Now())
	if deadline, bounded := req.Context().Deadline(); !ok || (bounded && time.Until(deadline) <= wait) {
		return resp, nil
	}
	if req.GetBody != nil {
		if again.Body, err = req.GetBody(); err != nil {
			return resp, nil
		}
	}
	_ = resp.Body.Close()

	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-timer.C:
		return t.do(again)
	case <-req.Context().Done():
		return nil, req.Context().Err()
	}
}

// retryAfter reads how long to wait before asking again. A 429 was turned away
// before anything ran, so any method may repeat. A 503 does not promise that,
// so only a read does.
func retryAfter(method string, resp *http.Response, now time.Time) (time.Duration, bool) {
	switch {
	case resp.StatusCode == http.StatusTooManyRequests:
	case resp.StatusCode == http.StatusServiceUnavailable && !isModifyingMethod(method):
	default:
		return 0, false
	}
	header := strings.TrimSpace(resp.Header.Get("Retry-After"))
	var wait time.Duration
	if seconds, err := strconv.ParseUint(header, 10, 16); err == nil {
		wait = time.Duration(seconds) * time.Second
	} else if at, err := http.ParseTime(header); err == nil {
		wait = max(0, at.Sub(now))
	} else {
		return 0, false
	}
	return wait, wait <= maxRetryAfter
}
