package adt

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// ExtensionRequest sends one core-approved extension request. The caller must
// classify read requests; every mutation passes through checkMutation here.
func (c *Client) ExtensionRequest(ctx context.Context, method, path string, query url.Values, accept, contentType string, body []byte, stateful bool, mutation *MutationContext) (*Response, error) {
	if !strings.HasPrefix(path, "/sap/bc/adt/") || strings.ContainsAny(path, "?#") || strings.HasPrefix(path, "//") {
		return nil, fmt.Errorf("extension ADT path must be a local /sap/bc/adt/ path")
	}
	if mutation != nil {
		if err := c.checkMutation(ctx, *mutation); err != nil {
			return nil, err
		}
	} else if method != http.MethodGet && method != http.MethodHead && method != http.MethodPost {
		return nil, fmt.Errorf("extension read request refuses %s", method)
	}
	return c.transport.Request(ctx, path, &RequestOptions{Method: method, Query: query, Accept: accept, ContentType: contentType, Body: body, Stateful: stateful})
}
