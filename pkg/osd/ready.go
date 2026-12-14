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

// ReadyPath is OSD's readiness endpoint: {"ready":true} once it serves.
const ReadyPath = "/osd/ready"

// ErrExited is returned by WaitReady when the process stopped first.
var ErrExited = errors.New("osd: the process exited before it was ready")

func getJSON(ctx context.Context, client *http.Client, u string, v any, auth bool) (int, error) {
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Accept", "application/json")
	if auth {
		// OSD has no logon check; vsp sends what it will send later.
		req.SetBasicAuth(User, "osd")
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err := json.Unmarshal(b, v); err != nil {
		return resp.StatusCode, fmt.Errorf("GET %s: %s, not JSON", u, resp.Status)
	}
	return resp.StatusCode, nil
}

// Ready asks base once and reports whether OSD says {"ready":true}.
func Ready(ctx context.Context, client *http.Client, base string) (bool, error) {
	var v struct {
		Ready bool `json:"ready"`
	}
	code, err := getJSON(ctx, client, strings.TrimRight(base, "/")+ReadyPath, &v, false)
	if code == http.StatusNotFound {
		return false, fmt.Errorf("%s answers 404: this OSD release predates it", ReadyPath)
	}
	if err != nil {
		return false, err
	}
	return code == http.StatusOK && v.Ready, nil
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

// SystemInformationPath is where ADT reports the SID, client and user.
const SystemInformationPath = "/sap/bc/adt/core/http/systeminformation"

// CheckSID asks the ADT system information resource for the SID and refuses
// anything but OSD, so the printed SAP_EXPECT pin is true.
func CheckSID(ctx context.Context, client *http.Client, base string) error {
	var v struct {
		SystemID string `json:"systemID"`
	}
	code, err := getJSON(ctx, client, strings.TrimRight(base, "/")+SystemInformationPath, &v, true)
	if err != nil {
		return fmt.Errorf("osd: read the SID: %w", err)
	}
	if code != http.StatusOK {
		return fmt.Errorf("osd: read the SID: %s answered %d", SystemInformationPath, code)
	}
	if got := strings.ToUpper(strings.TrimSpace(v.SystemID)); got != SID {
		return fmt.Errorf("osd: the system reports SID %q, not %s; SAP_EXPECT=%s.%s/%s would refuse it (an OSD release older than the pin, or an OSD_SID/STG_ADT_SID override)", got, SID, SID, Client, User)
	}
	return nil
}
