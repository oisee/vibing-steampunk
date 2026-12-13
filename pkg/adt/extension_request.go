package adt

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// CheckExtensionPath refuses an extension ADT path that is not a plain local
// /sap/bc/adt/ path: no query or fragment in it, no empty, "." or ".."
// segment, no encoded dot or backslash that a server could turn into one.
func CheckExtensionPath(path string) error {
	bad := !strings.HasPrefix(path, "/sap/bc/adt/") || strings.ContainsAny(path, "?#\\") ||
		strings.Contains(strings.ToLower(path), "%2e") || strings.Contains(strings.ToLower(path), "%5c")
	if !bad {
		segs := strings.Split(strings.TrimPrefix(path, "/"), "/")
		for i, seg := range segs {
			if seg == "." || seg == ".." || (seg == "" && i != len(segs)-1) {
				bad = true
				break
			}
		}
	}
	if bad {
		return fmt.Errorf("extension ADT path %q must be a local /sap/bc/adt/ path", path)
	}
	return nil
}

// ExtensionRequest sends one extension request (pkg/mcpext Env.ADT). The
// caller has applied the class rules; a non-nil mutation goes through
// checkMutation here -- the declared operation, then the package allowlist,
// failing closed -- before anything is sent. Without a mutation only GET,
// HEAD and POST pass, and the caller has limited POST to read endpoints.
//
// A stateful write is inside an extension's own lock chain, so its package
// lookup is sent in that stateful session too: a stateless request between
// LOCK and the write would retire the lock handle (#91).
func (c *Client) ExtensionRequest(ctx context.Context, method, path string, query url.Values, accept, contentType string, body []byte, stateful bool, mutation *MutationContext) (*Response, error) {
	if err := CheckExtensionPath(path); err != nil {
		return nil, err
	}
	// An extension's call never inherits a "package already checked" mark
	// from whatever context it runs in: its own lookup always runs.
	ctx = context.WithValue(ctx, mutationPackageCheckedKey{}, map[string]struct{}(nil))
	if mutation != nil {
		m := *mutation
		if stateful && m.LockHandle == "" {
			m.LockHandle = "(stateful extension request)"
		}
		if err := c.checkMutation(ctx, m); err != nil {
			return nil, err
		}
	} else if method != http.MethodGet && method != http.MethodHead && method != http.MethodPost {
		return nil, fmt.Errorf("extension request %s needs a mutation context", method)
	}
	return c.transport.Request(ctx, path, &RequestOptions{Method: method, Query: query, Accept: accept, ContentType: contentType, Body: body, Stateful: stateful})
}
