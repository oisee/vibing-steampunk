package adt

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
)

// GetTransformation reads the source of an XSLT program or a simple transformation.
func (c *Client) GetTransformation(ctx context.Context, name string) (string, error) {
	if err := c.checkSafety(OpRead, "GetTransformation"); err != nil {
		return "", err
	}
	resp, err := c.transport.Request(ctx, "/sap/bc/adt/xslt/transformations/"+url.PathEscape(name)+"/source/main", &RequestOptions{
		Method: http.MethodGet,
		Accept: "text/plain",
	})
	if err != nil {
		return "", fmt.Errorf("reading transformation %s: %w", name, err)
	}
	return string(resp.Body), nil
}
