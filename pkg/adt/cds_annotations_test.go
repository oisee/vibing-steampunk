package adt

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestCDSAnnotations(t *testing.T) {
	route := func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/sap/bc/adt/ddic/cds/annotation/definitions" || r.Header.Get("Accept") != annotationMedia {
			t.Errorf("request %s %s %v", r.Method, r.URL, r.Header.Get("Accept"))
		}
		_, _ = io.WriteString(w, `<cds:annotation><cds:definitions>@Scope: [#VIEW]
define annotation Demo : Boolean;
@Scope: [#VIEW]
define annotation Other : String(10);
`+strings.Repeat("define annotation Sample : Boolean;\n", 25)+`</cds:definitions></cds:annotation>`)
	}
	c := newStubbedClient(t, &adtRecorder{}, route)
	ctx := context.Background()
	if got, err := c.GetCDSAnnotations(ctx, "@dEm"); err != nil || len(got.Definitions) != 1 || got.Definitions[0] != "define annotation Demo : Boolean;" || got.Truncated {
		t.Fatalf("%+v %v", got, err)
	}
	if got, err := c.GetCDSAnnotations(ctx, ""); err != nil || len(got.Definitions) != 20 || !got.Truncated {
		t.Fatalf("%+v %v", got, err)
	}
	blocked := newStubbedClient(t, &adtRecorder{}, func(http.ResponseWriter, *http.Request) { t.Error("unexpected request") }, WithSafety(SafetyConfig{DisallowedOps: "R"}))
	if _, err := blocked.GetCDSAnnotations(ctx, ""); err == nil {
		t.Fatal("read allowed")
	}
}

func TestCDSAnnotationCharacterLimit(t *testing.T) {
	c := newStubbedClient(t, &adtRecorder{}, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `<cds:annotation><cds:definitions>DEFINE ANNOTATION Demo : String(10); // `+strings.Repeat("ü", 17000)+`</cds:definitions></cds:annotation>`)
	})
	ctx := context.Background()
	got, err := c.GetCDSAnnotations(ctx, "Demo")
	if err != nil || !got.Truncated || len(got.Definitions) != 1 || len([]rune(got.Definitions[0])) != 16000 {
		t.Fatalf("expected a truncated declaration, err=%v", err)
	}
	if got, err := c.GetCDSAnnotations(ctx, "missing"); err != nil || got.Truncated || len(got.Definitions) != 0 {
		t.Fatalf("missing declaration: %+v, %v", got, err)
	}
}
