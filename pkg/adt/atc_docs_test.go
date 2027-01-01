package adt

import (
	"context"
	"io"
	"net/http"
	"testing"
)

func TestATCDocumentation(t *testing.T) {
	const uri = "/sap/bc/adt/documentation/atc/documents/itemid/00000000000000000000000000000004/index/5692"
	wl, err := parseATCWorklist([]byte(`<atcworklist:worklist atcworklist:id="WL1" xmlns:atcworklist="http://www.sap.com/adt/atc/worklist"><atcworklist:objects>` +
		`<atcobject:object adtcore:name="ZCL_DEMO" xmlns:atcobject="http://www.sap.com/adt/atc/object" xmlns:adtcore="http://www.sap.com/adt/core"><atcobject:findings>` +
		`<atcfinding:finding atcfinding:priority="3" xmlns:atcfinding="http://www.sap.com/adt/atc/finding">` +
		`<atom:link href="` + uri + `" rel="http://www.sap.com/adt/relations/documentation" type="text/html" xmlns:atom="http://www.w3.org/2005/Atom"/>` +
		`<atom:link href="/sap/bc/adt/other" rel="http://www.sap.com/adt/relations/other" xmlns:atom="http://www.w3.org/2005/Atom"/>` +
		`</atcfinding:finding></atcobject:findings></atcobject:object></atcworklist:objects></atcworklist:worklist>`))
	if err != nil || wl.Objects[0].Findings[0].Documentation != uri {
		t.Fatalf("worklist %+v, err %v", wl, err)
	}

	c := newStubbedClient(t, &adtRecorder{}, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == uri {
			_, _ = io.WriteString(w, `<html><head><style>p { color: red }</style></head><body><h1>Text elements</h1>`+
				"\n\n\n"+`<p>Use <b>text symbols</b> &amp; keep them short.</p><ul><li>One</li><li>Two</li></ul></body></html>`)
		}
	})
	got, err := c.GetATCDocumentation(context.Background(), uri)
	if want := "Text elements\n\nUse text symbols & keep them short.\nOne\nTwo"; err != nil || got != want {
		t.Errorf("got %q, err %v, want %q", got, err, want)
	}
	// An older link names the object, a namespace with its slashes escaped.
	if _, err := c.GetATCDocumentation(context.Background(), atcDocsPath+"documents/WL1/findings/%2FDEMO%2FCL_X/CLAS/C1/0028/-1"); err != nil {
		t.Errorf("the link of an object in a namespace: %v", err)
	}
	for _, bad := range []string{"", "/sap/bc/adt/oo/classes/zcl_demo", atcDocsPath + "../../oo/classes", atcDocsPath + "%2e%2e/x", atcDocsPath + "x%2f..%2f..%2fy"} {
		if _, err := c.GetATCDocumentation(context.Background(), bad); err == nil {
			t.Errorf("%q was read", bad)
		}
	}
}
