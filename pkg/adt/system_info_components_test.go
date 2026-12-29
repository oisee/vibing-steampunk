package adt

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

// #114: /sap/bc/adt/system/components serves an Atom feed and nothing else. It
// answers any other Accept with 406 "Accepted content types:
// application/atom+xml;type=feed", so GetInstalledComponents failed on every
// call. Each entry is one component: the id is its name and the title is
// "release;support package;support package level;description".
func TestGetInstalledComponentsReadsAtomFeed(t *testing.T) {
	const feed = `<?xml version="1.0" encoding="utf-8"?>` +
		`<atom:feed xmlns:atom="http://www.w3.org/2005/Atom">` +
		`<atom:author><atom:name>SAP SE</atom:name></atom:author>` +
		`<atom:title>Installed Components</atom:title>` +
		`<atom:updated>2026-01-01T00:00:00Z</atom:updated>` +
		`<atom:entry><atom:id>SAP_BASIS</atom:id><atom:title>757;SAPK-75701INSAPBASIS;0001;SAP Basis Component</atom:title></atom:entry>` +
		// "n/a" is how the feed says that no support package is installed.
		`<atom:entry><atom:id>HOME</atom:id><atom:title>DEV;n/a;0000;Customer Development (Standard)</atom:title></atom:entry>` +
		// The description is free text and comes last, so it keeps its semicolons.
		`<atom:entry><atom:id>ZADDON</atom:id><atom:title>100;n/a;0000;Tools; internal</atom:title></atom:entry>` +
		`</atom:feed>`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("x-csrf-token", "AbCdEfGhIjKlMnOpQrStUv==")
		if r.URL.Path != "/sap/bc/adt/system/components" {
			_, _ = w.Write([]byte("ok"))
			return
		}
		if !strings.Contains(r.Header.Get("Accept"), "application/atom+xml") {
			w.WriteHeader(http.StatusNotAcceptable)
			_, _ = w.Write([]byte("Accepted content types: application/atom+xml;type=feed"))
			return
		}
		w.Header().Set("Content-Type", "application/atom+xml; type=feed")
		_, _ = w.Write([]byte(feed))
	}))
	t.Cleanup(srv.Close)

	c := NewClient(srv.URL, "developer", "secret", WithClient("001"))
	got, err := c.GetInstalledComponents(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	want := []InstalledComponent{
		{Name: "SAP_BASIS", Release: "757", SupportPack: "SAPK-75701INSAPBASIS", Description: "SAP Basis Component"},
		{Name: "HOME", Release: "DEV", Description: "Customer Development (Standard)"},
		{Name: "ZADDON", Release: "100", Description: "Tools; internal"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("GetInstalledComponents:\n got %+v\nwant %+v", got, want)
	}
}

// A title in another shape is reported, not guessed at.
func TestGetInstalledComponentsRejectsUnknownTitle(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("x-csrf-token", "AbCdEfGhIjKlMnOpQrStUv==")
		_, _ = w.Write([]byte(`<atom:feed xmlns:atom="http://www.w3.org/2005/Atom">` +
			`<atom:entry><atom:id>SAP_BASIS</atom:id><atom:title>SAP Basis Component</atom:title></atom:entry></atom:feed>`))
	}))
	t.Cleanup(srv.Close)

	c := NewClient(srv.URL, "developer", "secret", WithClient("001"))
	got, err := c.GetInstalledComponents(t.Context())
	if err == nil || !strings.Contains(err.Error(), "SAP_BASIS") {
		t.Errorf("got %+v, err %v; want an error naming SAP_BASIS", got, err)
	}
}
