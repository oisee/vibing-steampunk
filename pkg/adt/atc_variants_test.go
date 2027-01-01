package adt

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

const testATCVariantsXML = `<?xml version="1.0" encoding="utf-8"?><nameditem:namedItemList xmlns:nameditem="http://www.sap.com/adt/nameditem"><nameditem:totalItemCount>2</nameditem:totalItemCount><nameditem:namedItem><nameditem:name>ABAP_CLOUD_DEVELOPMENT_DEFAULT</nameditem:name><nameditem:description>Cloud</nameditem:description><nameditem:data/></nameditem:namedItem><nameditem:namedItem><nameditem:name>ZDEMO_CHECKS</nameditem:name><nameditem:description/><nameditem:data/></nameditem:namedItem></nameditem:namedItemList>`

func TestATCCheckVariantName(t *testing.T) {
	cases := []struct {
		name, variant string
		listStatus    int
		sent, errText string
	}{
		{name: "sends the system's spelling", variant: "zdemo_checks", listStatus: 200, sent: "ZDEMO_CHECKS"},
		{name: "unknown name is refused", variant: "ZTYPO", listStatus: 200, errText: `"ZTYPO" does not exist`},
		{name: "a wildcard is no name", variant: "Z*", listStatus: 200, errText: "does not exist"},
		{name: "no list on this system", variant: "/DEMO/A&B", listStatus: 404, sent: "/DEMO/A&B"},
		{name: "list not permitted", variant: "ZTYPO", listStatus: 403, sent: "ZTYPO"},
		{name: "server error", variant: "ZTYPO", listStatus: 500, errText: "listing ATC check variants"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sent := ""
			c := newStubbedClient(t, &adtRecorder{}, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/sap/bc/adt/atc/variants":
					w.WriteHeader(tc.listStatus)
					if tc.listStatus == http.StatusOK {
						_, _ = io.WriteString(w, testATCVariantsXML)
					}
				case "/sap/bc/adt/atc/worklists":
					sent = r.URL.Query().Get("checkVariant")
					_, _ = io.WriteString(w, "DEMO-WORKLIST")
				}
			})
			id, err := c.GetATCCheckVariant(context.Background(), tc.variant)
			if tc.errText != "" {
				if err == nil || !strings.Contains(err.Error(), tc.errText) || sent != "" {
					t.Fatalf("err = %v, sent %q; want an error with %q and no worklist", err, sent, tc.errText)
				}
				return
			}
			if err != nil || id != "DEMO-WORKLIST" || sent != tc.sent {
				t.Fatalf("got id %q, sent %q, err %v; want sent %q", id, sent, err, tc.sent)
			}
		})
	}
}

func TestListATCVariants(t *testing.T) {
	query := ""
	c := newStubbedClient(t, &adtRecorder{}, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/sap/bc/adt/atc/variants" {
			query = r.URL.Query().Get("name")
			_, _ = io.WriteString(w, testATCVariantsXML)
		}
	})
	got, err := c.ListATCVariants(context.Background(), "")
	if err != nil || len(got) != 2 || got[0] != (ATCVariant{Name: "ABAP_CLOUD_DEVELOPMENT_DEFAULT", Description: "Cloud"}) {
		t.Fatalf("got %+v, err %v", got, err)
	}
	if query != "*" {
		t.Errorf("name = %q, want *", query)
	}

	query = ""
	c.config.Safety.DisallowedOps = "R"
	if _, err := c.ListATCVariants(context.Background(), ""); err == nil || query != "" {
		t.Errorf("reads are disallowed, got err %v, query %q", err, query)
	}
}
