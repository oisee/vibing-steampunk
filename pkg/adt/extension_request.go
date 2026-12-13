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
	lower := strings.ToLower(path)
	bad := !strings.HasPrefix(path, "/sap/bc/adt/") || strings.ContainsAny(path, "?#\\\x00") ||
		strings.Contains(lower, "%2e") || strings.Contains(lower, "%5c") || strings.Contains(lower, "%00")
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

// ExtensionRequest sends one read request for an extension (pkg/mcpext
// Env.ADT): GET, HEAD, or a POST the caller has matched against the core's
// read-POST allowlist. Raw ADT is read-only for extensions; their writes go
// through the typed, gated client methods instead.
func (c *Client) ExtensionRequest(ctx context.Context, method, path string, query url.Values, accept, contentType string, body []byte, stateful bool) (*Response, error) {
	if err := CheckExtensionPath(path); err != nil {
		return nil, err
	}
	if method != http.MethodGet && method != http.MethodHead && method != http.MethodPost {
		return nil, fmt.Errorf("extension ADT request refuses %s: raw ADT is read-only for extensions", method)
	}
	return c.transport.Request(ctx, path, &RequestOptions{Method: method, Query: query, Accept: accept, ContentType: contentType, Body: body, Stateful: stateful})
}

// WithoutMutationMarks returns ctx without any "package already checked"
// mark, so every gate run under it does its own package lookup. Extension
// calls start from it: a mark set elsewhere cannot vouch for their writes.
func WithoutMutationMarks(ctx context.Context) context.Context {
	return context.WithValue(ctx, mutationPackageCheckedKey{}, map[string]struct{}(nil))
}

// ActivateGated is Activate behind the full mutation gate: the activation
// operation, then the package allowlist for objectURL (resolved from the
// object, fail closed), before anything is sent.
func (c *Client) ActivateGated(ctx context.Context, objectURL, objectName string) (*ActivationResult, error) {
	if err := c.checkMutation(ctx, MutationContext{Op: OpActivate, OpName: "Activate", ObjectURL: objectURL}); err != nil {
		return nil, err
	}
	return c.Activate(ctx, objectURL, objectName)
}
