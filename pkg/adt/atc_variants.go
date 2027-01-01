package adt

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// ATCVariant is one ATC check variant of the system.
type ATCVariant struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// ListATCVariants lists the check variants whose name matches pattern ("*" is the wildcard, empty means all).
func (c *Client) ListATCVariants(ctx context.Context, pattern string) ([]ATCVariant, error) {
	if err := c.checkSafety(OpRead, "ListATCVariants"); err != nil {
		return nil, err
	}
	pattern = strings.TrimSpace(pattern)
	if pattern == "" {
		pattern = "*"
	}
	resp, err := c.transport.Request(ctx, "/sap/bc/adt/atc/variants", &RequestOptions{
		Method: http.MethodGet,
		Query:  url.Values{"name": {pattern}},
		Accept: "application/vnd.sap.adt.nameditems.v1+xml",
	})
	if err != nil {
		return nil, fmt.Errorf("listing ATC check variants: %w", err)
	}
	var list struct {
		Items []struct {
			Name        string `xml:"name"`
			Description string `xml:"description"`
		} `xml:"namedItem"`
	}
	if err := xml.Unmarshal(resp.Body, &list); err != nil {
		return nil, fmt.Errorf("parsing ATC check variants: %w", err)
	}
	variants := []ATCVariant{}
	for _, it := range list.Items {
		if it.Name != "" {
			variants = append(variants, ATCVariant{Name: it.Name, Description: it.Description})
		}
	}
	return variants, nil
}

// knownATCVariant returns the variant's name as the system spells it. SAP does not reject an unknown
// name: it runs the variant DEFAULT instead, and nothing in the result says so.
// A system that does not offer the list, or a user who may not read it, gets the name back unchecked.
func (c *Client) knownATCVariant(ctx context.Context, name string) (string, error) {
	variants, err := c.ListATCVariants(ctx, name)
	if err != nil {
		var apiErr *APIError
		if errors.As(err, &apiErr) {
			switch apiErr.StatusCode {
			case http.StatusForbidden, http.StatusNotFound, http.StatusNotAcceptable:
				return name, nil
			}
		}
		return "", err
	}
	for _, v := range variants {
		if strings.EqualFold(v.Name, name) {
			return v.Name, nil
		}
	}
	return "", fmt.Errorf("check variant %q does not exist on this system; SAP would run DEFAULT instead", name)
}
