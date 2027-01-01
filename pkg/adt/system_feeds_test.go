package adt

import (
	"context"
	"io"
	"net/http"
	"testing"
	"time"
)

func TestSystemFeeds(t *testing.T) {
	c := newInMemoryClient(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// SAP answers 406 to any other Accept.
		if r.Header.Get("Accept") != "application/atom+xml;type=feed" || r.URL.Query().Get("$top") != "5" {
			t.Errorf("sent %s, Accept %q", r.URL, r.Header.Get("Accept"))
		}
		switch r.URL.Path {
		case "/sap/bc/adt/runtime/systemmessages":
			_, _ = io.WriteString(w, `<atom:feed xmlns:atom="http://www.w3.org/2005/Atom"/>`)
		case "/sap/bc/adt/gw/errorlog":
			_, _ = io.WriteString(w, `<?xml version="1.0" encoding="utf-8"?><atom:feed xmlns:atom="http://www.w3.org/2005/Atom"><atom:title>SAP Gateway Error Log</atom:title>
<atom:entry><atom:author><atom:name>TESTUSER (Test User)</atom:name></atom:author>
<atom:title>Backend Error: Division by zero</atom:title><atom:id>BackendError/0123ABCD</atom:id><atom:updated>2026-11-22T15:37:36Z</atom:updated>
<atom:summary type="html">&lt;style&gt;td {color: red}&lt;/style&gt;&lt;h4&gt;Header Information&lt;/h4&gt;&lt;table&gt;&lt;tr&gt;&lt;td&gt;Short Text&lt;/td&gt;&lt;td&gt;a &amp;lt; b&lt;/td&gt;&lt;/tr&gt;&lt;tr&gt;&lt;td&gt;Client&lt;/td&gt;&lt;td&gt;001&lt;/td&gt;&lt;/tr&gt;&lt;/table&gt;</atom:summary></atom:entry></atom:feed>`)
		}
	}))

	messages, err := c.SystemMessages(context.Background(), 5)
	if err != nil || messages == nil || len(messages) != 0 {
		t.Errorf("empty feed = %v, %v; want an empty list", messages, err)
	}
	errs, err := c.GatewayErrors(context.Background(), 5)
	if err != nil || len(errs) != 1 {
		t.Fatalf("errors = %v, %v", errs, err)
	}
	want := FeedEntry{
		ID: "BackendError/0123ABCD", At: time.Date(2026, 11, 22, 15, 37, 36, 0, time.UTC),
		User: "TESTUSER (Test User)", Title: "Backend Error: Division by zero",
		Text: "Header Information\nShort Text a < b\nClient 001",
	}
	if errs[0] != want {
		t.Errorf("got %+v, want %+v", errs[0], want)
	}
}

func TestSystemFeedsAreGated(t *testing.T) {
	c := newInMemoryClient(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		t.Errorf("sent %s", r.URL)
	}), func(c *Config) { c.Safety.DisallowedOps = "R" })
	if _, err := c.SystemMessages(context.Background(), 5); err == nil {
		t.Error("SystemMessages ran although reads are disallowed")
	}
	if _, err := c.GatewayErrors(context.Background(), 5); err == nil {
		t.Error("GatewayErrors ran although reads are disallowed")
	}
}
