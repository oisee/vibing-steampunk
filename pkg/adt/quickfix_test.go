package adt

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

const (
	quickFixTestClass    = "/sap/bc/adt/oo/classes/zcl_demo"
	quickFixTestProposal = "/sap/bc/adt/quickfixes/proposals/com.sap.demo/create_method"
	quickFixEvaluation   = `<?xml version="1.0"?><qf:evaluationResults xmlns:qf="http://www.sap.com/adt/quickfixes" xmlns:adtcore="http://www.sap.com/adt/core">
<evaluationResult><adtcore:objectReference adtcore:uri="` + quickFixTestProposal + `" adtcore:name="Create method" adtcore:description="Adds RUN"/>
<userContent> state &amp; more </userContent>
<affectedObjects><unit><content>  other
</content><adtcore:objectReference adtcore:uri="/sap/bc/adt/oo/classes/zcl_other/source/main"/></unit></affectedObjects></evaluationResult></qf:evaluationResults>`
	quickFixProposal = `<?xml version="1.0"?><qf:proposalResult xmlns:qf="http://www.sap.com/adt/quickfixes" xmlns:adtcore="http://www.sap.com/adt/core"><deltas>
<unit><content>  METHODS run.
</content><adtcore:objectReference adtcore:uri="/sap/bc/adt/oo/classes/zcl_demo/source/main#start=3,0"/></unit>
<unit><content>x</content><adtcore:objectReference adtcore:uri="/sap/bc/adt/oo/classes/zcl_demo/source/main#start=5,2;end=6,4"/></unit>
</deltas></qf:proposalResult>`
)

func TestQuickFixEdits(t *testing.T) {
	var proposalBody string
	c := newInMemoryClient(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-CSRF-Token", "token")
		switch {
		case r.URL.Path == quickFixPath+"evaluation":
			if got, want := r.URL.Query().Get("uri"), quickFixTestClass+"/source/main#start=4,7"; got != want {
				t.Errorf("evaluation uri = %q, want %q", got, want)
			}
			_, _ = io.WriteString(w, quickFixEvaluation)
		case strings.HasPrefix(r.URL.Path, quickFixProposalPath):
			// Any query makes SAP miss the proposal.
			if r.URL.Path != quickFixTestProposal || r.URL.RawQuery != "" {
				t.Errorf("proposal sent to %s, want %s", r.URL, quickFixTestProposal)
			}
			if r.Header.Get("sap-client") != "100" || r.Header.Get("sap-language") != "DE" {
				t.Errorf("client/language headers = %q/%q", r.Header.Get("sap-client"), r.Header.Get("sap-language"))
			}
			body, _ := io.ReadAll(r.Body)
			proposalBody = string(body)
			_, _ = io.WriteString(w, quickFixProposal)
		}
	}), WithClient("100"), WithLanguage("DE"))

	edits, err := c.QuickFixEdits(context.Background(), quickFixTestClass, "a < b", 4, 7, quickFixTestProposal)
	if err != nil {
		t.Fatal(err)
	}
	uri := quickFixTestClass + "/source/main"
	want := []QuickFixEdit{
		{URI: uri, Start: QuickFixPosition{3, 0}, End: QuickFixPosition{3, 0}, Content: "  METHODS run.\n"},
		{URI: uri, Start: QuickFixPosition{5, 2}, End: QuickFixPosition{6, 4}, Content: "x"},
	}
	if len(edits) != len(want) || edits[0] != want[0] || edits[1] != want[1] {
		t.Errorf("edits = %+v, want %+v", edits, want)
	}
	for _, part := range []string{"<content>a &lt; b</content>", "<userContent> state &amp; more </userContent>", "zcl_other/source/main"} {
		if !strings.Contains(proposalBody, part) {
			t.Errorf("proposal body lacks %q:\n%s", part, proposalBody)
		}
	}

	if _, err := c.QuickFixEdits(context.Background(), quickFixTestClass, "a", 4, 7, "gone"); err == nil {
		t.Error("a fix SAP does not offer must fail")
	}
}

// SAP dumps when it evaluates a class that does not exist.
func TestQuickFixesMissingClass(t *testing.T) {
	c := newInMemoryClient(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, quickFixPath) {
			t.Error("evaluation sent for a missing class")
		}
		http.NotFound(w, r)
	}))
	if _, err := c.QuickFixes(context.Background(), quickFixTestClass, "x", 1, 0); !IsNotFoundError(err) {
		t.Errorf("err = %v, want not found", err)
	}
}
