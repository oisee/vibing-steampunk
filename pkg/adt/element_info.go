package adt

import (
	"context"
	"encoding/xml"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

// ElementInfo is what ADT shows for an element on F2: the parameters of a
// method or function module, the components of a class, the fields of a table.
type ElementInfo struct {
	Type          string            `json:"type"`
	Name          string            `json:"name"`
	Documentation string            `json:"documentation,omitempty"`
	Properties    map[string]string `json:"properties,omitempty"`
	Elements      []ElementInfo     `json:"elements,omitempty"`
}

var markupTag = regexp.MustCompile(`<[^>]*>`)

type elementInfoXML struct {
	Type          string `xml:"http://www.sap.com/adt/core type,attr"`
	Name          string `xml:"http://www.sap.com/adt/core name,attr"`
	Documentation []struct {
		Rel  string `xml:"rel,attr"`
		Text string `xml:",chardata"`
	} `xml:"documentation"`
	Entries []struct {
		Key   string `xml:"key,attr"`
		Value string `xml:",chardata"`
	} `xml:"properties>entry"`
	Elements []elementInfoXML `xml:"elementInfo"`
}

func (x elementInfoXML) info() ElementInfo {
	info := ElementInfo{Type: x.Type, Name: x.Name}
	for _, d := range x.Documentation {
		// ABAP Doc is HTML that starts with the short text again.
		if info.Documentation == "" || d.Rel == "abapdoc" {
			info.Documentation = strings.TrimSpace(html.UnescapeString(markupTag.ReplaceAllString(d.Text, "")))
		}
	}
	for _, e := range x.Entries {
		if info.Properties == nil {
			info.Properties = map[string]string{}
		}
		info.Properties[e.Key] = e.Value
	}
	for _, child := range x.Elements {
		info.Elements = append(info.Elements, child.info())
	}
	return info
}

// ElementFullName is the ABAP full name of an object, or of a method of a class
// or interface: \TY:ZCL_DEMO\ME:RUN. Classes, interfaces and dictionary types
// share the tag TY. An interface method of a class is given as ZIF_DEMO~RUN.
func ElementFullName(objectType, name, method string) string {
	name, method = strings.ToUpper(strings.TrimSpace(name)), strings.ToUpper(strings.TrimSpace(method))
	if strings.HasPrefix(name, `\`) {
		return name
	}
	switch strings.ToUpper(objectType) {
	case "FUNC", "FUGR/FF":
		return `\FU:` + name
	case "DOMA", "DOMA/DD":
		return `\DO:` + name
	}
	if method == "" {
		return `\TY:` + name
	}
	if intf, m, ok := strings.Cut(method, "~"); ok {
		return `\TY:` + name + `\IN:` + intf + `\ME:` + m
	}
	return `\TY:` + name + `\ME:` + method
}

// GetElementInfo reads the element with the given ABAP full name.
func (c *Client) GetElementInfo(ctx context.Context, fullName string) (*ElementInfo, error) {
	if err := c.checkSafety(OpRead, "GetElementInfo"); err != nil {
		return nil, err
	}
	resp, err := c.transport.Request(ctx, "/sap/bc/adt/abapsource/codecompletion/elementinfo", &RequestOptions{
		Method:      http.MethodPost,
		Query:       url.Values{"fullname": {fullName}},
		ContentType: "text/plain",
		Accept:      "application/vnd.sap.adt.elementinfo+xml",
	})
	if err != nil {
		return nil, fmt.Errorf("reading element info of %s: %w", fullName, err)
	}
	// SAP answers for an unknown element with 200 and no body.
	if len(resp.Body) == 0 {
		return nil, fmt.Errorf("SAP knows no element %s", fullName)
	}
	var doc elementInfoXML
	if err := xml.Unmarshal(resp.Body, &doc); err != nil {
		return nil, fmt.Errorf("parsing element info of %s: %w", fullName, err)
	}
	info := doc.info()
	return &info, nil
}
