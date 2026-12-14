package osd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// ReadyPaths are asked in order. /osd/ready is the maintainers' readiness
// endpoint; /osd/serving answers {"ready":true,...} on releases that predate it.
var ReadyPaths = []string{"/osd/ready", "/osd/serving"}

// ErrExited is returned by WaitReady when the process stopped first.
var ErrExited = errors.New("osd: the process exited before it was ready")

// Ready asks base once and reports whether OSD says {"ready":true}.
func Ready(ctx context.Context, client *http.Client, base string) (bool, error) {
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Second}
	}
	var last error
	for _, p := range ReadyPaths {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(base, "/")+p, nil)
		if err != nil {
			return false, err
		}
		resp, err := client.Do(req)
		if err != nil {
			return false, err
		}
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		resp.Body.Close()
		if resp.StatusCode == http.StatusNotFound {
			last = fmt.Errorf("%s: 404", p)
			continue
		}
		var v struct {
			Ready bool `json:"ready"`
		}
		if resp.StatusCode == http.StatusOK && json.Unmarshal(b, &v) == nil {
			return v.Ready, nil
		}
		// Starting: OSD may answer 503 with {"ready":false,...}.
		return false, nil
	}
	return false, last
}

// WaitReady polls base until it is ready, the timeout passes, ctx ends, or
// exited is closed (the process stopped).
func WaitReady(ctx context.Context, base string, timeout, interval time.Duration, exited <-chan struct{}) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		if ok, _ := Ready(ctx, nil, base); ok {
			return nil
		}
		select {
		case <-exited:
			return ErrExited
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return fmt.Errorf("osd: not ready after %s", timeout)
			}
			return ctx.Err()
		case <-t.C:
		}
	}
}
