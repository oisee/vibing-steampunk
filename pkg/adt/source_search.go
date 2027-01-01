package adt

import (
	"context"
	"encoding/xml"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// SourceSearchHit is one source SAP found the text in.
type SourceSearchHit struct {
	Type string `json:"type"`
	Name string `json:"name"`
	// Include is set when the source is an include of the object, e.g. a
	// class's test classes. Lines count in the include then.
	Include string             `json:"include,omitempty"`
	Matches []SourceSearchLine `json:"matches"`
}

// SourceSearchLine is one place in a source, with the text SAP shows around it.
type SourceSearchLine struct {
	Line int    `json:"line,omitempty"`
	Text string `json:"text"`
}

var (
	sourceSearchObject   = regexp.MustCompile(`objectName:([^,#]+)`)
	sourceSearchPosition = regexp.MustCompile(`(?:#start=|\bposition:)(\d+)`)
	sourceSearchBold     = regexp.MustCompile(`</?b>`)
)

// SearchSource searches the source code of the whole system for a text, on
// the server. objectType (CLAS, PROG, FUNC, ...) and packageName narrow it.
func (c *Client) SearchSource(ctx context.Context, text, objectType, packageName string, maxResults int) ([]SourceSearchHit, error) {
	if err := c.checkSafety(OpSearch, "SearchSource"); err != nil {
		return nil, err
	}
	if maxResults <= 0 {
		maxResults = 50
	}
	query := url.Values{
		"searchString":    {text},
		"searchFromIndex": {"1"},
		"searchToIndex":   {strconv.Itoa(maxResults)},
	}
	if objectType != "" {
		query.Set("objectType", sourceSearchType(objectType))
	}
	if packageName != "" {
		query.Set("packageName", strings.ToUpper(packageName))
	}
	resp, err := c.transport.Request(ctx, "/sap/bc/adt/repository/informationsystem/textsearch", &RequestOptions{
		Method: http.MethodGet,
		Query:  query,
	})
	if err != nil {
		return nil, fmt.Errorf("searching source: %w", err)
	}
	return parseSourceSearch(resp.Body)
}

// sourceSearchType is the short name the search knows a type by: CLAS for
// CLAS/OC, FUNC for FUGR/FF.
func sourceSearchType(objectType string) string {
	objectType = strings.ToUpper(strings.TrimSpace(objectType))
	if objectType == "FUGR/FF" {
		return "FUNC"
	}
	short, _, _ := strings.Cut(objectType, "/")
	return short
}

func parseSourceSearch(data []byte) ([]SourceSearchHit, error) {
	var answer struct {
		XMLName xml.Name `xml:"textSearchResult"`
		Objects []struct {
			URI  string `xml:"uri,attr"`
			Main struct {
				Name string `xml:"name,attr"`
				Type string `xml:"type,attr"`
			} `xml:"adtMainObject"`
			Lines []struct {
				URI     string `xml:"uri,attr"`
				Content string `xml:"content"`
			} `xml:"textLines>textLine"`
		} `xml:"textSearchObjects>textSearchObject"`
	}
	if err := xml.Unmarshal(data, &answer); err != nil {
		return nil, fmt.Errorf("parsing source search: %w", err)
	}
	hits := []SourceSearchHit{}
	for _, o := range answer.Objects {
		// Packages and owning classes come along as parents, without lines.
		if len(o.Lines) == 0 {
			continue
		}
		hit := SourceSearchHit{Type: o.Main.Type, Name: o.Main.Name}
		if m := sourceSearchObject.FindStringSubmatch(unescapeQuery(o.URI)); m != nil {
			hit.Name = m[1]
			// The include of a class is its name padded with "=" to 30, then a suffix.
			if owner, _, padded := strings.Cut(m[1], "="); padded {
				hit.Name, hit.Include = owner, m[1]
			} else if o.Main.Type == "CLAS/I" && len(m[1]) > 30 { // a name of 30 characters has no padding
				hit.Name, hit.Include = m[1][:30], m[1]
			}
		}
		for _, l := range o.Lines {
			line := SourceSearchLine{Text: strings.Join(strings.Fields(html.UnescapeString(sourceSearchBold.ReplaceAllString(l.Content, ""))), " ")}
			if m := sourceSearchPosition.FindStringSubmatch(unescapeQuery(l.URI)); m != nil {
				line.Line, _ = strconv.Atoi(m[1])
			}
			hit.Matches = append(hit.Matches, line)
		}
		hits = append(hits, hit)
	}
	return hits, nil
}

func unescapeQuery(s string) string {
	if decoded, err := url.PathUnescape(s); err == nil {
		return decoded
	}
	return s
}
