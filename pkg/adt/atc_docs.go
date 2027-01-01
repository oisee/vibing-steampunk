package adt

import (
	"context"
	"fmt"
	"html"
	"net/http"
	"regexp"
	"strings"
)

const atcDocsPath = "/sap/bc/adt/documentation/atc/"

var (
	atcDocsHidden = regexp.MustCompile(`(?is)<(style|script|head)\b.*?</(style|script|head)>`)
	atcDocsBreak  = regexp.MustCompile(`(?i)<(br|/p|/div|/h\d|/li|/tr|/table|/pre)\b[^>]*>`)
	atcDocsTag    = regexp.MustCompile(`<[^>]*>`)
	atcDocsEmpty  = regexp.MustCompile(`\n[ \t]*(\n[ \t]*)+`)
)

// GetATCDocumentation reads SAP's explanation of a finding as text: what the check looks for and how
// to correct it. uri is the finding's Documentation.
func (c *Client) GetATCDocumentation(ctx context.Context, uri string) (string, error) {
	if err := c.checkSafety(OpRead, "GetATCDocumentation"); err != nil {
		return "", err
	}
	if !strings.HasPrefix(uri, atcDocsPath) || strings.ContainsAny(uri, "?#") || validateGatedObjectURL(uri) != nil {
		return "", fmt.Errorf("%q is not the documentation link of an ATC finding (%s...)", uri, atcDocsPath)
	}
	resp, err := c.transport.Request(ctx, uri, &RequestOptions{Method: http.MethodGet, Accept: "text/html"})
	if err != nil {
		return "", fmt.Errorf("reading the documentation of the finding: %w", err)
	}
	text := atcDocsHidden.ReplaceAllString(string(resp.Body), "")
	text = atcDocsBreak.ReplaceAllString(text, "\n")
	text = html.UnescapeString(atcDocsTag.ReplaceAllString(text, ""))
	return strings.TrimSpace(atcDocsEmpty.ReplaceAllString(text, "\n\n")), nil
}
