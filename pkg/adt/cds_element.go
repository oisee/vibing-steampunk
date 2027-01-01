package adt

import (
	"context"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// DDICElement is a CDS view, a table or one of their fields as the dictionary resolves it.
type DDICElement struct {
	Type        string            `json:"type,omitempty"`
	Name        string            `json:"name"`
	URI         string            `json:"uri,omitempty"`
	Description string            `json:"description,omitempty"`
	Properties  map[string]string `json:"properties,omitempty"`
	Elements    []DDICElement     `json:"elements,omitempty"`
}

type ddicElementXML struct {
	Type        string `xml:"type,attr"`
	Name        string `xml:"name,attr"`
	URI         string `xml:"uri,attr"`
	Description string `xml:"documentation"`
	Entries     []struct {
		Key   string `xml:"key,attr"`
		Value string `xml:",chardata"`
	} `xml:"properties>entry"`
	Elements []ddicElementXML `xml:"elementInfo"`
}

func (x ddicElementXML) element() DDICElement {
	e := DDICElement{Type: x.Type, Name: x.Name, URI: x.URI, Description: x.Description}
	if len(x.Entries) > 0 {
		e.Properties = make(map[string]string, len(x.Entries))
	}
	for _, entry := range x.Entries {
		e.Properties[entry.Key] = entry.Value
	}
	for _, child := range x.Elements {
		e.Elements = append(e.Elements, child.element())
	}
	return e
}

// GetDDICElement reads a data source with its fields ("spfli") or one field ("spfli.deptime").
func (c *Client) GetDDICElement(ctx context.Context, path string) (*DDICElement, error) {
	if err := c.checkSafety(OpRead, "GetDDICElement"); err != nil {
		return nil, err
	}
	path = strings.ToLower(strings.TrimSpace(path))
	if path == "" {
		return nil, fmt.Errorf("a data source or SOURCE.FIELD is required")
	}
	resp, err := c.transport.Request(ctx, "/sap/bc/adt/ddic/ddl/elementinfo", &RequestOptions{
		Method: http.MethodGet,
		Query: url.Values{
			"path":                    {path},
			"getTargetForAssociation": {"false"},
			"getExtensionViews":       {"true"},
			"getSecondaryObjects":     {"true"},
		},
		Accept: "application/vnd.sap.adt.elementinfo+xml",
	})
	if err != nil {
		return nil, fmt.Errorf("reading element info of %s: %w", path, err)
	}
	var doc ddicElementXML
	if len(resp.Body) > 0 {
		if err := xml.Unmarshal(resp.Body, &doc); err != nil {
			return nil, fmt.Errorf("parsing element info of %s: %w", path, err)
		}
	}
	// An unknown element is a 200 whose elementInfo has no name.
	if doc.Name == "" {
		return nil, fmt.Errorf("the dictionary knows no element %s", path)
	}
	e := doc.element()
	return &e, nil
}
