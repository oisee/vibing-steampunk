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
// segment, and no percent escape but %2f (the namespace slash), so nothing
// the server decodes can turn into a dot, a backslash or another path than
// the one the gates matched. %2f decodes to "/" (the transport sends it so),
// so the dot-segment check runs on the decoded path too: ..%2f.. is two dot
// segments. Gates that match a path match DecodedExtensionPath.
func CheckExtensionPath(path string) error {
	bad := !strings.HasPrefix(path, "/sap/bc/adt/") || strings.ContainsAny(path, "?#\\\x00") || hasOtherEscape(path) || !plainPathChars(path)
	if !bad {
		segs := strings.Split(strings.TrimPrefix(path, "/"), "/")
		for i, seg := range segs {
			if seg == "." || seg == ".." || (seg == "" && i != len(segs)-1) {
				bad = true
				break
			}
		}
	}
	if !bad {
		for _, seg := range strings.Split(DecodedExtensionPath(path), "/") {
			if seg == "." || seg == ".." {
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

// DecodedExtensionPath is path, lower-cased, with %2f decoded to "/": the
// path the server routes once CheckExtensionPath has passed it (%2f is the
// only escape it lets through).
func DecodedExtensionPath(path string) string {
	return strings.ReplaceAll(strings.ToLower(path), "%2f", "/")
}

// plainPathChars reports whether every byte of path is one an ADT object path
// is spelled with: letters, digits, "/", "_", "-", ".", "~", "$", "=" (class
// pool includes, ZCL_X=====CCAU) and "%" (left to hasOtherEscape). Anything
// else, ";" (matrix parameters, which a server may strip before routing),
// ",", "+", "@", ":", spaces, non-ASCII, is refused rather than guessed at.
func plainPathChars(path string) bool {
	for i := 0; i < len(path); i++ {
		ch := path[i]
		switch {
		case ch >= 'a' && ch <= 'z', ch >= 'A' && ch <= 'Z', ch >= '0' && ch <= '9':
		case strings.IndexByte("/_-.~$=%", ch) >= 0:
		default:
			return false
		}
	}
	return true
}

// hasOtherEscape reports whether s holds a percent sign that is not the start
// of %2f (either case).
func hasOtherEscape(s string) bool {
	for i := strings.IndexByte(s, '%'); i >= 0; i = strings.IndexByte(s, '%') {
		if i+3 > len(s) || !strings.EqualFold(s[i:i+3], "%2f") {
			return true
		}
		s = s[i+3:]
	}
	return false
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
