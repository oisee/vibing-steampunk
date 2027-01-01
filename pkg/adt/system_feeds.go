package adt

import (
	"context"
	"encoding/xml"
	"fmt"
	"html"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// FeedEntry is one entry of a system feed.
type FeedEntry struct {
	ID    string    `json:"id"`
	At    time.Time `json:"at"`
	User  string    `json:"user,omitempty"`
	Title string    `json:"title"`
	Text  string    `json:"text,omitempty"`
}

// SystemMessages reads the system messages now on show (SM02).
func (c *Client) SystemMessages(ctx context.Context, limit int) ([]FeedEntry, error) {
	return c.systemFeed(ctx, "SystemMessages", "/sap/bc/adt/runtime/systemmessages", limit)
}

// GatewayErrors reads the SAP Gateway error log (/IWFND/ERROR_LOG, /IWBEP/ERROR_LOG).
// Text holds the whole error document: header, service, context, source and call stack.
func (c *Client) GatewayErrors(ctx context.Context, limit int) ([]FeedEntry, error) {
	return c.systemFeed(ctx, "GatewayErrors", "/sap/bc/adt/gw/errorlog", limit)
}

func (c *Client) systemFeed(ctx context.Context, opName, path string, limit int) ([]FeedEntry, error) {
	if err := c.checkSafety(OpRead, opName); err != nil {
		return nil, err
	}
	resp, err := c.transport.Request(ctx, path, &RequestOptions{
		Query:  url.Values{"$top": {strconv.Itoa(limit)}},
		Accept: "application/atom+xml;type=feed",
	})
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}
	var feed struct {
		Entries []struct {
			ID      string    `xml:"id"`
			Title   string    `xml:"title"`
			Updated time.Time `xml:"updated"`
			User    string    `xml:"author>name"`
			Summary string    `xml:"summary"`
		} `xml:"entry"`
	}
	if err := xml.Unmarshal(resp.Body, &feed); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", path, err)
	}
	entries := make([]FeedEntry, 0, len(feed.Entries))
	for _, e := range feed.Entries {
		entries = append(entries, FeedEntry{ID: e.ID, At: e.Updated, User: e.User, Title: e.Title, Text: feedText(e.Summary)})
	}
	return entries, nil
}

var (
	feedHidden = regexp.MustCompile(`(?is)<(style|script)\b.*?</(style|script)>`)
	feedBreak  = regexp.MustCompile(`(?i)<br\s*/?>|</(p|div|tr|li|h[1-6]|table)>`)
	feedTag    = regexp.MustCompile(`<[^>]*>`)
	feedSpaces = regexp.MustCompile(`[ \t\x{a0}]+`)
)

// feedText turns the HTML of a feed entry into plain lines.
func feedText(s string) string {
	s = feedHidden.ReplaceAllString(s, "")
	s = feedBreak.ReplaceAllString(s, "\n")
	s = html.UnescapeString(feedTag.ReplaceAllString(s, " "))
	var lines []string
	for line := range strings.Lines(s) {
		if line = strings.TrimSpace(feedSpaces.ReplaceAllString(line, " ")); line != "" {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}
