package adt

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

const testADTNotFound = `<?xml version="1.0" encoding="utf-8"?><exc:exception xmlns:exc="http://www.sap.com/abapxml/types/communicationframework"><type id="ExceptionResourceNotFound"/></exc:exception>`

// After a partial import, each zip object is read back: 404 is "not
// created", a type without an ADT URL is "not checked", only GETs go out.
func TestCheckGitZipObjects(t *testing.T) {
	rec := &adtRecorder{}
	cl := newStubbedClient(t, rec, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sap/bc/adt/programs/programs/zdemo_report", "/sap/bc/adt/ddic/dataelements/zdemo_dtel":
			_, _ = io.WriteString(w, "<x/>")
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, testADTNotFound)
		}
	})
	objs := []GitZipObject{
		{Type: "DTEL", Name: "ZDEMO_DTEL"}, {Type: "TABL", Name: "ZDEMO_TABL"},
		{Type: "PROG", Name: "ZDEMO_REPORT"}, {Type: "CLAS", Name: "ZCL_DEMO_LATE"}, {Type: "ZZZZ", Name: "ZDEMO_ODD"},
	}
	res := cl.CheckGitZipObjects(context.Background(), objs)
	if got := res.Summary(); got != "not created: TABL ZDEMO_TABL, CLAS ZCL_DEMO_LATE; not checked: ZZZZ ZDEMO_ODD" {
		t.Errorf("summary %q", got)
	}
	if res.Checked != 4 || res.Present != 2 || res.Total != 5 {
		t.Errorf("checked %d, present %d, total %d", res.Checked, res.Present, res.Total)
	}
	for _, c := range rec.snapshot() {
		if c.method != http.MethodGet {
			t.Errorf("%s %s: the check only reads", c.method, c.path)
		}
	}
}

// At most GitZipCheckLimit reads, and none after a 403.
func TestCheckGitZipObjectsBounded(t *testing.T) {
	rec := &adtRecorder{}
	cl := newStubbedClient(t, rec, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "zdemo_2") {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		_, _ = io.WriteString(w, "<x/>")
	})
	var objs []GitZipObject
	for i := 0; i < GitZipCheckLimit+50; i++ {
		objs = append(objs, GitZipObject{Type: "PROG", Name: fmt.Sprintf("ZDEMO_%d", i)})
	}
	res := cl.CheckGitZipObjects(context.Background(), objs)
	gets := 0
	for _, c := range rec.snapshot() {
		if c.method == http.MethodGet && strings.Contains(c.path, "/programs/programs/") {
			gets++
		}
	}
	if gets != 3 || res.Checked != 3 || !strings.Contains(res.Note, "HTTP 403") || !strings.Contains(res.Note, "first 200") {
		t.Errorf("%d GETs, checked %d, note %q", gets, res.Checked, res.Note)
	}

	rec2 := &adtRecorder{}
	cl2 := newStubbedClient(t, rec2, func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "<x/>") })
	res = cl2.CheckGitZipObjects(context.Background(), objs)
	if res.Checked != GitZipCheckLimit || res.Present != GitZipCheckLimit {
		t.Errorf("checked %d, present %d, want %d", res.Checked, res.Present, GitZipCheckLimit)
	}
}

func TestGitImportNeedsZipCheck(t *testing.T) {
	for _, c := range []struct {
		st   *GitImportStatus
		want bool
	}{
		{nil, false},
		{&GitImportStatus{State: GitJobPending}, false},
		{&GitImportStatus{State: GitJobFailed}, true},
		{&GitImportStatus{State: GitJobDone, Result: &GitImportResult{Outcome: GitImported}}, false},
		{&GitImportStatus{State: GitJobDone, Result: &GitImportResult{Outcome: GitRefused}}, false},
		{&GitImportStatus{State: GitJobDone, Result: &GitImportResult{Outcome: GitFailed}}, true},
		{&GitImportStatus{State: GitJobDone, Result: &GitImportResult{Outcome: GitImportedWithErrors}}, true},
	} {
		if got := GitImportNeedsZipCheck(c.st); got != c.want {
			t.Errorf("%+v: %t", c.st, got)
		}
	}
}

// A PROG include and a TABL structure live outside the usual collection:
// found there, they exist; missing only when both addresses answer 404.
func TestCheckGitZipObjectsAlternativeCollections(t *testing.T) {
	cl := newStubbedClient(t, &adtRecorder{}, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sap/bc/adt/programs/includes/zdemo_include", "/sap/bc/adt/ddic/structures/zdemo_struct":
			_, _ = io.WriteString(w, "<x/>")
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, testADTNotFound)
		}
	})
	res := cl.CheckGitZipObjects(context.Background(), []GitZipObject{
		{Type: "PROG", Name: "ZDEMO_INCLUDE"}, {Type: "TABL", Name: "ZDEMO_STRUCT"},
		{Type: "PROG", Name: "ZDEMO_GONE"}, {Type: "TABL", Name: "ZDEMO_GONE_T"},
	})
	if got := res.Summary(); got != "not created: PROG ZDEMO_GONE, TABL ZDEMO_GONE_T" || res.Present != 2 {
		t.Errorf("summary %q, present %d", got, res.Present)
	}
}

// A 401 sends the credentials once, and stops the check: the rest is
// unchecked. So do a 5xx and a transport error.
func TestCheckGitZipObjectsStops(t *testing.T) {
	objs := []GitZipObject{{Type: "PROG", Name: "ZDEMO_A"}, {Type: "PROG", Name: "ZDEMO_B"}, {Type: "PROG", Name: "ZDEMO_C"}}
	for _, status := range []int{http.StatusUnauthorized, http.StatusInternalServerError, http.StatusServiceUnavailable} {
		rec := &adtRecorder{}
		cl := newStubbedClient(t, rec, func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "zdemo_a") {
				_, _ = io.WriteString(w, "<x/>")
				return
			}
			w.WriteHeader(status)
		})
		res := cl.CheckGitZipObjects(context.Background(), objs)
		gets := 0
		for _, c := range rec.snapshot() {
			if strings.HasSuffix(c.path, "zdemo_b") {
				gets++
			}
			if strings.HasSuffix(c.path, "zdemo_c") {
				t.Errorf("%d: read on after the stop: %s", status, c.path)
			}
		}
		if gets != 1 {
			t.Errorf("%d: ZDEMO_B read %d times, want once", status, gets)
		}
		if len(res.Missing) != 0 || len(res.Unchecked) != 2 || !strings.Contains(res.Note, fmt.Sprint(status)) {
			t.Errorf("%d: missing %v, unchecked %v, note %q", status, res.Missing, res.Unchecked, res.Note)
		}
	}

	cl := newStubbedClient(t, &adtRecorder{}, func(http.ResponseWriter, *http.Request) {})
	cl.config.BaseURL = "http://127.0.0.1:1"
	res := cl.CheckGitZipObjects(context.Background(), objs)
	if res.Checked != 1 || len(res.Unchecked) != 3 || !strings.Contains(res.Note, "transport error") {
		t.Errorf("transport error: checked %d, unchecked %v, note %q", res.Checked, res.Unchecked, res.Note)
	}
}
