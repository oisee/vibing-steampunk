package adt

import (
	"context"
	"encoding/xml"
	"fmt"
	"net/http"
	"regexp"
	"strings"
)

const annotationMedia = "application/vnd.sap.adt.cds.annotation.definitions.v1+xml, application/vnd.sap.adt.cds.annotation.definitions.v2+xml"

var annotationStart = regexp.MustCompile(`(?im)^[ \t]*define\s+annotation\s+([[:alnum:]_/]+)`)

type CDSAnnotations struct {
	Definitions []string `json:"definitions"`
	Truncated   bool     `json:"truncated"`
}

// GetCDSAnnotations filters declaration names locally. The endpoint returns one source document.
func (c *Client) GetCDSAnnotations(ctx context.Context, name string) (*CDSAnnotations, error) {
	if err := c.checkSafety(OpRead, "GetCDSAnnotations"); err != nil {
		return nil, err
	}
	resp, err := c.transport.Request(ctx, "/sap/bc/adt/ddic/cds/annotation/definitions", &RequestOptions{Method: http.MethodGet, Accept: annotationMedia})
	if err != nil {
		return nil, err
	}
	var doc struct {
		XMLName xml.Name `xml:"annotation"`
		Source  string   `xml:"definitions"`
	}
	if err := xml.Unmarshal(resp.Body, &doc); err != nil {
		return nil, err
	}
	starts := annotationStart.FindAllStringSubmatchIndex(doc.Source, -1)
	if len(starts) == 0 {
		return nil, fmt.Errorf("no CDS annotation declarations found in definitions")
	}
	filter := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(name), "@"))
	out := &CDSAnnotations{Definitions: []string{}}
	remaining := 16000
	for i, m := range starts {
		if !strings.Contains(strings.ToLower(doc.Source[m[2]:m[3]]), filter) {
			continue
		}
		end := len(doc.Source)
		if i+1 < len(starts) {
			end = starts[i+1][0]
		}
		source := doc.Source[m[0]:end]
		// The next declaration's metadata may precede its DEFINE statement.
		if j := strings.Index(source, "\n@"); j >= 0 {
			source = source[:j]
		}
		snippet := []rune(strings.TrimSpace(source))
		if len(out.Definitions) == 20 || remaining == 0 {
			out.Truncated = true
			break
		}
		if len(snippet) > remaining {
			snippet = snippet[:remaining]
			out.Truncated = true
		}
		out.Definitions = append(out.Definitions, string(snippet))
		remaining -= len(snippet)
	}
	return out, nil
}
