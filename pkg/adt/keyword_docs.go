package adt

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"golang.org/x/net/html"
)

const keywordDocsPath = "/sap/bc/adt/docu/abap/langu"

// keywordDocsVersions are the entries of the version list on SAP's pages.
var keywordDocsVersions = map[string]string{"standard": "X", "cloud": "5"}

// KeywordDocsRequest asks for one topic, or searches the index for a query.
type KeywordDocsRequest struct {
	Query string
	// Topic is the name SAP gives a page, e.g. ABAPSELECT.
	Topic string
	// Version of the topic: "standard" or "cloud"; empty is the system's default.
	Version string
}

// KeywordTopic is a page of the keyword documentation.
type KeywordTopic struct {
	Name string `json:"name"`
	Text string `json:"text"`
}

// KeywordDocs is a page of the ABAP keyword documentation as plain text.
// Topics are the pages it links to: the hits, when it answers a query.
type KeywordDocs struct {
	Title  string         `json:"title"`
	Text   string         `json:"text"`
	Topics []KeywordTopic `json:"topics,omitempty"`
}

// GetKeywordDocs reads the ABAP keyword documentation of the connected system.
// It returns nil when there is no such page or hit, which SAP answers with HTTP 200.
func (c *Client) GetKeywordDocs(ctx context.Context, req KeywordDocsRequest) (*KeywordDocs, error) {
	if err := c.checkSafety(OpRead, "GetKeywordDocs"); err != nil {
		return nil, err
	}
	language := c.config.Language
	if language == "" {
		language = "EN"
	}
	params := url.Values{"format": {"eclipse"}, "language": {language}}
	switch {
	case req.Topic == "" && req.Query == "":
		return nil, fmt.Errorf("a query or a topic is required")
	case req.Topic == "" && req.Version != "":
		return nil, fmt.Errorf("a version goes with a topic, not with a query")
	case req.Topic == "":
		params.Set("query", req.Query)
	case req.Version != "":
		version, ok := keywordDocsVersions[strings.ToLower(req.Version)]
		if !ok {
			return nil, fmt.Errorf("unknown documentation version %q: use standard or cloud", req.Version)
		}
		// The form of the links on SAP's own pages, the only one that names a version.
		params = url.Values{"version": {version}, "style": {""}, "object": {strings.ToUpper(req.Topic)}}
	default:
		params.Set("object", strings.ToUpper(req.Topic))
	}

	resp, err := c.transport.Request(ctx, keywordDocsPath, &RequestOptions{
		Method: http.MethodGet,
		Query:  params,
		Accept: "application/vnd.sap.adt.docu.v1+html",
	})
	if err != nil {
		return nil, fmt.Errorf("reading the ABAP keyword documentation: %w", err)
	}
	docs, err := parseKeywordDocs(resp.Body)
	if err != nil {
		return nil, err
	}
	// The wording of a miss differs by release, but a result list always links its hits.
	if docs.Title == "Not found" || (req.Topic == "" && len(docs.Topics) == 0) {
		return nil, nil
	}
	return docs, nil
}

func parseKeywordDocs(body []byte) (*KeywordDocs, error) {
	page, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("parsing the ABAP keyword documentation: %w", err)
	}
	title, content := "", (*html.Node)(nil)
	for n := range page.Descendants() {
		if n.Type != html.ElementNode {
			continue
		}
		if n.Data == "title" && n.FirstChild != nil {
			title, _, _ = strings.Cut(n.FirstChild.Data, " | ")
		}
		if n.Data == "div" && htmlAttr(n, "id") == "column-right" {
			content = n
			break
		}
	}
	if content == nil {
		return nil, fmt.Errorf("the ABAP keyword documentation has no content block")
	}

	docs := &KeywordDocs{Title: title}
	var sb strings.Builder
	docs.render(&sb, content)
	docs.Text = strings.TrimSpace(blankLines.ReplaceAllString(sb.String(), "\n\n"))
	return docs, nil
}

var blankLines = regexp.MustCompile(`[ \t]*\n(?:[ \t]*\n)+`)

// render writes the text of a node and collects the topics it links to.
func (d *KeywordDocs) render(sb *strings.Builder, n *html.Node) {
	if n.Type == html.TextNode {
		sb.WriteString(strings.ReplaceAll(n.Data, "\u00a0", " "))
		return
	}
	before, after := "", ""
	switch n.Data {
	case "br":
		after = "\n"
	case "tr", "li", "div", "pre", "ul":
		before = "\n"
	case "td", "th":
		after = "\t"
	case "h1", "h2", "h3", "p":
		before, after = "\n\n", "\n"
	}
	if n.Data == "li" {
		before += "- "
	}
	sb.WriteString(before)
	start := sb.Len()
	for child := range n.ChildNodes() {
		d.render(sb, child)
	}
	if n.Data == "a" {
		d.addTopic(htmlAttr(n, "href"), strings.TrimSpace(sb.String()[start:]))
	}
	sb.WriteString(after)
}

func (d *KeywordDocs) addTopic(href, text string) {
	_, query, ok := strings.Cut(href, keywordDocsPath+"?")
	if !ok {
		return
	}
	params, err := url.ParseQuery(query)
	if err != nil {
		return
	}
	name, _, _ := strings.Cut(strings.ToUpper(params.Get("object")), "#")
	if name == "" {
		return
	}
	for _, known := range d.Topics {
		if known.Name == name {
			return
		}
	}
	d.Topics = append(d.Topics, KeywordTopic{Name: name, Text: text})
}

func htmlAttr(n *html.Node, name string) string {
	for _, a := range n.Attr {
		if a.Key == name {
			return a.Val
		}
	}
	return ""
}
