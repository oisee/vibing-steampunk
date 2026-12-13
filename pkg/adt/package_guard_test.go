package adt

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// tadirFake answers the repository search with no hit and the data preview
// with one TADIR row, and records every request and every SQL body it saw.
type tadirFake struct {
	*httptest.Server
	mu       sync.Mutex
	requests []string
	sql      []string
}

func newTADIRFake(t *testing.T) *tadirFake {
	t.Helper()
	f := &tadirFake{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.requests = append(f.requests, r.Method+" "+r.URL.Path)
		if strings.Contains(r.URL.Path, "/datapreview/") {
			f.sql = append(f.sql, string(body))
		}
		f.mu.Unlock()
		w.Header().Set("x-csrf-token", "test-token")
		switch {
		case strings.Contains(r.URL.Path, "/repository/informationsystem/search"):
			w.Header().Set("Content-Type", "application/xml")
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?><adtcore:objectReferences xmlns:adtcore="http://www.sap.com/adt/core"/>`))
		case strings.Contains(r.URL.Path, "/datapreview/"):
			w.Header().Set("Content-Type", "application/xml")
			_, _ = w.Write([]byte(tableXML(col("DEVCLASS", "ZPKG"))))
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *tadirFake) snapshot() (requests, sql []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.requests...), append([]string(nil), f.sql...)
}

// The TADIR lookup runs even under --block-free-sql, so the name the caller
// gives must reach SAP as one quoted literal: a quote in it is doubled.
func TestCheckObjectPackageByName_TADIRQuotesTheName(t *testing.T) {
	f := newTADIRFake(t)
	client := NewClient(f.URL, "user", "pass", WithAllowedPackages("Z*"), WithBlockFreeSQL())

	if err := client.CheckObjectPackageByName(context.Background(), "SSFO", "zform' OR obj_name <> '"); err != nil {
		t.Fatalf("CheckObjectPackageByName: %v", err)
	}
	_, sql := f.snapshot()
	if len(sql) != 1 {
		t.Fatalf("want one TADIR lookup, saw %d: %q", len(sql), sql)
	}
	if !strings.Contains(sql[0], "obj_name = 'ZFORM'' OR OBJ_NAME <> '''") {
		t.Errorf("the quote in the name is not doubled: %q", sql[0])
	}
}

// The object type goes into the TADIR statement unquoted, so anything but
// [A-Z0-9_] is refused before a request is sent, and the check fails closed.
func TestTADIRPackage_InvalidTypeSendsNothing(t *testing.T) {
	for _, objectType := range []string{"SSFO' OR", "SS FO", "ssfo", "SSFO'--", "SSFO\n"} {
		t.Run(objectType, func(t *testing.T) {
			f := newTADIRFake(t)
			client := NewClient(f.URL, "user", "pass", WithAllowedPackages("Z*"), WithBlockFreeSQL())

			pkg, err := client.tadirPackage(context.Background(), objectType, "ZFORM")
			if err == nil {
				t.Fatalf("type %q accepted, package %q", objectType, pkg)
			}
			if requests, _ := f.snapshot(); len(requests) != 0 {
				t.Errorf("type %q: requests were sent: %v", objectType, requests)
			}
		})
	}
}

// Through the public check, an invalid type sends no TADIR statement and the
// check refuses: an object whose package cannot be read is not allowed.
func TestCheckObjectPackageByName_InvalidTypeFailsClosed(t *testing.T) {
	for _, objectType := range []string{"SSFO' OR", "SS FO"} {
		t.Run(objectType, func(t *testing.T) {
			f := newTADIRFake(t)
			client := NewClient(f.URL, "user", "pass", WithAllowedPackages("Z*"), WithBlockFreeSQL())

			err := client.CheckObjectPackageByName(context.Background(), objectType, "ZFORM")
			if err == nil || !strings.Contains(err.Error(), "package metadata not found") {
				t.Fatalf("want a fail-closed refusal, got %v", err)
			}
			if _, sql := f.snapshot(); len(sql) != 0 {
				t.Errorf("a TADIR statement was sent for type %q: %q", objectType, sql)
			}
		})
	}
}

func TestPackageRefOf(t *testing.T) {
	const head = `<program:abapProgram xmlns:program="http://www.sap.com/adt/programs/programs" xmlns:adtcore="http://www.sap.com/adt/core" adtcore:name="ZDEMO_REPORT">`
	const tail = `</program:abapProgram>`

	tests := []struct {
		name string
		body string
		want string
	}{
		{
			name: "program",
			body: head + `<adtcore:packageRef adtcore:uri="/sap/bc/adt/packages/zpkg" adtcore:type="DEVC/K" adtcore:name="ZPKG"/>` + tail,
			want: "ZPKG",
		},
		{
			name: "lower case name",
			body: head + `<adtcore:packageRef adtcore:uri="/sap/bc/adt/packages/zpkg" adtcore:type="DEVC/K" adtcore:name="zpkg"/>` + tail,
			want: "ZPKG",
		},
		{
			name: "local package",
			body: head + `<adtcore:packageRef adtcore:uri="/sap/bc/adt/packages/%24tmp" adtcore:type="DEVC/K" adtcore:name="$TMP"/>` + tail,
			want: "$TMP",
		},
		{
			name: "nested only",
			body: head + `<program:child><adtcore:packageRef adtcore:name="ZOTHER"/></program:child>` + tail,
			want: "",
		},
		{
			name: "no packageRef",
			body: head + tail,
			want: "",
		},
		{
			// A packageRef from another namespace naming an allowed package,
			// placed before the real one, must not decide the package.
			name: "foreign namespace first",
			body: head + `<evil:packageRef xmlns:evil="urn:example:evil" adtcore:name="$TMP"/>` +
				`<adtcore:packageRef adtcore:name="ZOTHER"/>` + tail,
			want: "ZOTHER",
		},
		{
			name: "foreign namespace only",
			body: head + `<packageRef xmlns="urn:example:evil" adtcore:name="$TMP"/>` + tail,
			want: "",
		},
		{
			name: "two packageRefs",
			body: head + `<adtcore:packageRef adtcore:name="$TMP"/><adtcore:packageRef adtcore:name="ZOTHER"/>` + tail,
			want: "",
		},
		{
			name: "name attribute from another namespace",
			body: head + `<adtcore:packageRef xmlns:evil="urn:example:evil" evil:name="$TMP"/>` + tail,
			want: "",
		},
		{
			name: "two name attributes",
			body: head + `<adtcore:packageRef adtcore:name="ZOTHER" adtcore:name="$TMP"/>` + tail,
			want: "",
		},
		{
			name: "empty name",
			body: head + `<adtcore:packageRef adtcore:name=" "/>` + tail,
			want: "",
		},
		{
			name: "truncated after the packageRef",
			body: head + `<adtcore:packageRef adtcore:name="$TMP"/><program:child>`,
			want: "",
		},
		{
			name: "malformed after the packageRef",
			body: head + `<adtcore:packageRef adtcore:name="$TMP"/><a></b>` + tail,
			want: "",
		},
		{
			name: "second root element",
			body: head + `<adtcore:packageRef adtcore:name="$TMP"/>` + tail + head + tail,
			want: "",
		},
		{
			name: "not xml",
			body: `REPORT zdemo_report.`,
			want: "",
		},
		{
			name: "empty",
			body: ``,
			want: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := packageRefOf([]byte(tt.body)); got != tt.want {
				t.Errorf("packageRefOf() = %q, want %q", got, tt.want)
			}
		})
	}
}
