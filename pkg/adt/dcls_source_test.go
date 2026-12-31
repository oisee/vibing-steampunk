package adt

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

const dclsURL = "/sap/bc/adt/acm/dcl/sources/zi_demo"
const dclsSource = "define role ZI_DEMO { grant select on ZI_DEMO where inheriting conditions from super; }"

func dclsRoute(pkg string, exists bool, createBody *string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "informationsystem/search"):
			_, _ = io.WriteString(w, strings.Replace(searchXMLFor(dclsURL, "ZI_DEMO", pkg), `adtcore:type="PROG/P"`, `adtcore:type="DCLS/DL"`, 1))
		case r.Method == http.MethodGet && r.URL.Path == dclsURL+"/source/main":
			if !exists {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_, _ = io.WriteString(w, dclsSource)
		case r.Method == http.MethodPost && r.URL.Path == "/sap/bc/adt/acm/dcl/sources":
			body, _ := io.ReadAll(r.Body)
			*createBody = string(body)
			w.WriteHeader(http.StatusCreated)
		case strings.Contains(r.URL.Path, "/checkruns"):
			w.Header().Set("Content-Type", "application/vnd.sap.adt.checkmessages+xml")
			_, _ = io.WriteString(w, testEmptyCheckXML)
		case r.Method == http.MethodPost && r.URL.Query().Get("_action") == "LOCK":
			w.Header().Set("Content-Type", "application/vnd.sap.as+xml")
			_, _ = io.WriteString(w, testLockXML)
		}
	}
}

func TestDCLSWriteSource(t *testing.T) {
	for _, tc := range []struct {
		name, pkg, wantMode string
		exists              bool
	}{
		{"create", "$TMP", "created", false},
		{"update", "$TMP", "updated", true},
		{"forbidden package", "ZOTHER", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var createBody string
			rec := &adtRecorder{}
			client := newStubbedClient(t, rec, dclsRoute(tc.pkg, tc.exists, &createBody), WithAllowedPackages("$TMP"))
			result, err := client.WriteSource(context.Background(), "DCLS", "ZI_DEMO", dclsSource, &WriteSourceOptions{Package: "$TMP", Description: "A & B"})
			calls := rec.snapshot()

			if tc.wantMode == "" {
				if err == nil || !strings.Contains(err.Error(), "blocked by safety configuration") {
					t.Errorf("package refusal = %v, result %#v", err, result)
				}
				if indexOfCall(calls, isLock) >= 0 || indexOfCall(calls, isSourcePut) >= 0 {
					t.Errorf("forbidden package reached LOCK or PUT: %v", calls)
				}
				return
			}
			if err != nil || !result.Success || result.Mode != tc.wantMode {
				t.Fatalf("result = %#v, err %v, want %s; calls %v", result, err, tc.wantMode, calls)
			}
			if indexOfCall(calls, isSourcePut) < 0 {
				t.Errorf("no source PUT: %v", calls)
			}
			if !tc.exists {
				for _, want := range []string{"<dcl:dclSource", `xmlns:dcl="http://www.sap.com/adt/acm/dclsources"`, `adtcore:type="DCLS/DL"`, `adtcore:description="A &amp; B"`} {
					if !strings.Contains(createBody, want) {
						t.Errorf("create body lacks %q: %s", want, createBody)
					}
				}
			}
		})
	}
}

func TestDCLSRead(t *testing.T) {
	client := newStubbedClient(t, &adtRecorder{}, dclsRoute("$TMP", true, new(string)))
	source, err := client.GetSource(context.Background(), "DCLS", "ZI_DEMO", nil)
	if err != nil || source != dclsSource {
		t.Fatalf("GetSource = %q, %v", source, err)
	}
	if got := SourceReadURI("DCLS", "/DMO/I_X", nil); got != "/sap/bc/adt/acm/dcl/sources/%2Fdmo%2Fi_x/source/main" {
		t.Errorf("read URI = %q", got)
	}
}
