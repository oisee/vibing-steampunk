package adt

import (
	"context"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
)

// SystemUser is a user of the system. SAP gives no roles or authorizations here.
type SystemUser struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// ListSystemUsers lists the users whose ID matches query ("*" is the wildcard). An empty query
// and a limit of 0 are not sent, and SAP then lists all users.
func (c *Client) ListSystemUsers(ctx context.Context, query string, limit int) ([]SystemUser, error) {
	if err := c.checkSafety(OpRead, "ListSystemUsers"); err != nil {
		return nil, err
	}
	params := url.Values{}
	if query != "" {
		params.Set("querystring", query)
	}
	if limit > 0 {
		params.Set("maxcount", strconv.Itoa(limit))
	}
	resp, err := c.transport.Request(ctx, "/sap/bc/adt/system/users", &RequestOptions{
		Method: http.MethodGet,
		Query:  params,
		Accept: "application/atom+xml;type=feed",
	})
	if err != nil {
		return nil, fmt.Errorf("listing system users: %w", err)
	}
	var feed AtomFeed
	if err := xml.Unmarshal(resp.Body, &feed); err != nil {
		return nil, fmt.Errorf("parsing system users: %w", err)
	}
	users := make([]SystemUser, 0, len(feed.Entries))
	for _, e := range feed.Entries {
		users = append(users, SystemUser{ID: e.ID, Name: e.Title})
	}
	return users, nil
}
