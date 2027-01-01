package adt

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// GetTypeGroup reads the source of a type group (TYPE-POOL).
func (c *Client) GetTypeGroup(ctx context.Context, name string) (string, error) {
	if err := c.checkSafety(OpRead, "GetTypeGroup"); err != nil {
		return "", err
	}
	resp, err := c.transport.Request(ctx, "/sap/bc/adt/ddic/typegroups/"+url.PathEscape(strings.ToLower(name))+"/source/main", &RequestOptions{
		Method: http.MethodGet,
		Accept: "text/plain",
	})
	if err != nil {
		return "", fmt.Errorf("reading type group %s: %w", strings.ToUpper(name), err)
	}
	return string(resp.Body), nil
}
