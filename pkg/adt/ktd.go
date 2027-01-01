package adt

import (
	"context"
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// GetKTD reads a knowledge transfer document (SKTD) as Markdown. Such a document describes one
// object; each documented part of that object is a section with the part's id as its heading.
func (c *Client) GetKTD(ctx context.Context, name string) (string, error) {
	if err := c.checkSafety(OpRead, "GetKTD"); err != nil {
		return "", err
	}
	// The name in this URL is case-sensitive, in lower case.
	resp, err := c.transport.Request(ctx, "/sap/bc/adt/documentation/ktd/documents/"+url.PathEscape(strings.ToLower(name)), &RequestOptions{
		Method: http.MethodGet,
		Accept: "application/vnd.sap.adt.sktdv2+xml",
	})
	if err != nil {
		return "", fmt.Errorf("reading knowledge transfer document %s: %w", name, err)
	}
	text, err := ktdMarkdown(resp.Body)
	if err != nil {
		return "", fmt.Errorf("knowledge transfer document %s: %w", name, err)
	}
	return text, nil
}

func ktdMarkdown(data []byte) (string, error) {
	var doc struct {
		XMLName  xml.Name `xml:"docu"`
		Elements []struct {
			ID   string `xml:"id"`
			Text string `xml:"text"`
		} `xml:"element"`
	}
	if err := xml.Unmarshal(data, &doc); err != nil {
		return "", err
	}
	var sections []string
	for _, el := range doc.Elements {
		if strings.TrimSpace(el.Text) == "" {
			continue
		}
		text, err := base64.StdEncoding.DecodeString(strings.TrimSpace(el.Text))
		if err != nil {
			return "", fmt.Errorf("text of %s: %w", el.ID, err)
		}
		sections = append(sections, "## "+strings.TrimSpace(el.ID)+"\n\n"+strings.TrimSpace(string(text)))
	}
	if len(sections) == 0 {
		return "The document has no text yet.", nil
	}
	return strings.Join(sections, "\n\n"), nil
}
