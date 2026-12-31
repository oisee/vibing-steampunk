package adt

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// Quick fixes are what Ctrl+1 offers in Eclipse ADT. SAP evaluates the source
// it is sent, saved or not, and answers with text edits. Nothing is written.

const (
	quickFixPath         = "/sap/bc/adt/quickfixes/"
	quickFixProposalPath = quickFixPath + "proposals/"
)

// QuickFix is one proposal for a source position.
type QuickFix struct {
	ID          string `json:"id"` // what QuickFixEdits takes
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`

	state string         // opaque, handed back to SAP as it came
	units []quickFixUnit // other sources the fix needs
}

// QuickFixEdit replaces Start..End with Content. Start equals End for an insertion.
type QuickFixEdit struct {
	URI     string           `json:"uri"`
	Start   QuickFixPosition `json:"start"`
	End     QuickFixPosition `json:"end"`
	Content string           `json:"content"`
}

// QuickFixPosition is a 1-based line and a 0-based column.
type QuickFixPosition struct {
	Line   int `json:"line"`
	Column int `json:"column"`
}

type quickFixRef struct {
	URI         string `xml:"uri,attr"`
	Type        string `xml:"type,attr"`
	Name        string `xml:"name,attr"`
	Description string `xml:"description,attr"`
}

type quickFixUnit struct {
	Content string      `xml:"content"`
	Ref     quickFixRef `xml:"objectReference"`
}

// QuickFixes lists the fixes SAP offers at a position of source. An empty
// source means the saved one.
func (c *Client) QuickFixes(ctx context.Context, objectURL, source string, line, column int) ([]QuickFix, error) {
	fixes, _, err := c.quickFixes(ctx, objectURL, source, line, column)
	return fixes, err
}

// QuickFixEdits returns the edits of one fix from QuickFixes. The proposal is
// evaluated again, so the caller need not carry its opaque state.
func (c *Client) QuickFixEdits(ctx context.Context, objectURL, source string, line, column int, id string) ([]QuickFixEdit, error) {
	fixes, source, err := c.quickFixes(ctx, objectURL, source, line, column)
	if err != nil {
		return nil, err
	}
	for _, fix := range fixes {
		if fix.ID == id {
			return c.quickFixEdits(ctx, fix, quickFixURI(objectURL, line, column), source)
		}
	}
	return nil, fmt.Errorf("SAP does not offer quick fix %q at %d,%d", id, line, column)
}

func (c *Client) quickFixes(ctx context.Context, objectURL, source string, line, column int) ([]QuickFix, string, error) {
	if err := c.checkSafety(OpIntelligence, "QuickFixes"); err != nil {
		return nil, "", err
	}
	if source == "" {
		resp, err := c.transport.Request(ctx, quickFixSourceURL(objectURL), &RequestOptions{Accept: "text/plain"})
		if err != nil {
			return nil, "", fmt.Errorf("reading source: %w", err)
		}
		source = string(resp.Body)
	} else if owner := ooOwner.FindString(objectURL); owner != "" {
		// SAP dumps when it evaluates a class or interface that does not exist.
		if _, err := c.transport.Request(ctx, owner, &RequestOptions{Accept: acceptAny}); err != nil {
			return nil, "", fmt.Errorf("reading the object to fix: %w", err)
		}
	}

	resp, err := c.transport.Request(ctx, quickFixPath+"evaluation", &RequestOptions{
		Method:      http.MethodPost,
		Query:       url.Values{"uri": {quickFixURI(objectURL, line, column)}},
		Body:        []byte(source),
		ContentType: "application/*",
		Accept:      "application/*",
	})
	if err != nil {
		return nil, "", fmt.Errorf("evaluating quick fixes: %w", err)
	}
	var result struct {
		Results []struct {
			Ref   quickFixRef    `xml:"objectReference"`
			State string         `xml:"userContent"`
			Units []quickFixUnit `xml:"affectedObjects>unit"`
		} `xml:"evaluationResult"`
	}
	if err := xml.Unmarshal(resp.Body, &result); err != nil {
		return nil, "", fmt.Errorf("parsing quick fixes: %w", err)
	}
	fixes := make([]QuickFix, 0, len(result.Results))
	for _, r := range result.Results {
		fixes = append(fixes, QuickFix{ID: r.Ref.URI, Name: r.Ref.Name, Description: r.Ref.Description, state: r.State, units: r.Units})
	}
	return fixes, source, nil
}

func (c *Client) quickFixEdits(ctx context.Context, fix QuickFix, uri, source string) ([]QuickFixEdit, error) {
	if !strings.HasPrefix(fix.ID, quickFixProposalPath) {
		return nil, fmt.Errorf("SAP answered a quick fix outside %s: %q", quickFixProposalPath, fix.ID)
	}
	var units strings.Builder
	for _, u := range fix.units {
		fmt.Fprintf(&units, `<unit><content>%s</content><adtcore:objectReference adtcore:uri="%s" adtcore:type="%s" adtcore:name="%s"/></unit>`,
			escapeXML(u.Content), escapeXML(u.Ref.URI), escapeXML(u.Ref.Type), escapeXML(u.Ref.Name))
	}
	affected := ""
	if units.Len() > 0 {
		affected = "<affectedObjects>" + units.String() + "</affectedObjects>"
	}
	body := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<quickfixes:proposalRequest xmlns:quickfixes="http://www.sap.com/adt/quickfixes" xmlns:adtcore="http://www.sap.com/adt/core"><input><content>%s</content><adtcore:objectReference adtcore:uri="%s"/></input>%s<userContent>%s</userContent></quickfixes:proposalRequest>`,
		escapeXML(source), escapeXML(uri), affected, escapeXML(fix.state))

	resp, err := c.transport.Request(ctx, fix.ID, &RequestOptions{
		Method:      http.MethodPost,
		Body:        []byte(body),
		ContentType: "application/xml",
		Accept:      "application/xml",
	})
	if err != nil {
		return nil, fmt.Errorf("applying quick fix %q: %w", fix.Name, err)
	}
	var result struct {
		Units []quickFixUnit `xml:"deltas>unit"`
	}
	if err := xml.Unmarshal(resp.Body, &result); err != nil {
		return nil, fmt.Errorf("parsing quick fix edits: %w", err)
	}
	if len(result.Units) == 0 {
		return nil, errors.New("SAP returned no edits for this quick fix")
	}
	edits := make([]QuickFixEdit, 0, len(result.Units))
	for _, u := range result.Units {
		m := quickFixRange.FindStringSubmatch(u.Ref.URI)
		if m == nil {
			return nil, fmt.Errorf("SAP returned an edit without a position: %q", u.Ref.URI)
		}
		edit := QuickFixEdit{URI: m[1], Start: quickFixPosition(m[2], m[3]), Content: u.Content}
		edit.End = edit.Start
		if m[4] != "" {
			edit.End = quickFixPosition(m[4], m[5])
		}
		edits = append(edits, edit)
	}
	return edits, nil
}

var (
	ooOwner       = regexp.MustCompile(`(?i)^/sap/bc/adt/oo/(?:classes|interfaces)/[^/?#]+`)
	quickFixRange = regexp.MustCompile(`^([^#]*)#start=(\d+),(\d+)(?:;end=(\d+),(\d+))?`)
)

func quickFixPosition(line, column string) QuickFixPosition {
	l, _ := strconv.Atoi(line)
	col, _ := strconv.Atoi(column)
	return QuickFixPosition{Line: l, Column: col}
}

func quickFixURI(objectURL string, line, column int) string {
	return fmt.Sprintf("%s#start=%d,%d", quickFixSourceURL(objectURL), line, column)
}

// quickFixSourceURL adds /source/main to a plain object URL. A source URL and a
// class include, which is its own source, stay as they are.
func quickFixSourceURL(objectURL string) string {
	lower := strings.ToLower(objectURL)
	if strings.Contains(lower, "/source/") || (strings.Contains(lower, "/oo/classes/") && strings.Contains(lower, "/includes/")) {
		return objectURL
	}
	return strings.TrimSuffix(objectURL, "/") + "/source/main"
}
