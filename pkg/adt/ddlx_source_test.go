package adt

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

const ddlxURL = "/sap/bc/adt/ddic/ddlx/sources/zc_demo"
const ddlxSource = "@Metadata.layer: #CUSTOMER\nannotate entity ZC_DEMO with {};"

func TestDDLXCreateBodyAndReadURL(t *testing.T) {
	body := buildCreateObjectBody(CreateObjectOptions{
		ObjectType: ObjectTypeDDLX, Name: "ZC_DEMO", Description: `A & B`, PackageName: "$TMP", MasterLanguage: "DE",
	}, objectTypes[ObjectTypeDDLX], "TESTUSER")
	for _, want := range []string{`<ddlx:ddlxSource`, `adtcore:name="ZC_DEMO"`, `adtcore:type="DDLX/EX"`, `adtcore:description="A &amp; B"`, `adtcore:language="DE"`, `adtcore:uri="/sap/bc/adt/packages/$tmp"`, `adtcore:type="DEVC/K"`, `adtcore:name="$TMP"`} {
		if !strings.Contains(body, want) {
			t.Errorf("create body missing %q: %s", want, body)
		}
	}
	if got := GetSourceURL(ObjectTypeDDLX, "ZC_DEMO", ""); got != ddlxURL+"/source/main" {
		t.Fatalf("source URL = %q", got)
	}
	if got := SourceReadURI("DDLX", "ZC_DEMO", nil); got != ddlxURL+"/source/main" {
		t.Fatalf("read URI = %q", got)
	}
}

func ddlxRoute(rec *adtRecorder, pkg string, exists bool, createStatus int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "informationsystem/search"):
			_, _ = io.WriteString(w, strings.Replace(searchXMLFor(ddlxURL, "ZC_DEMO", pkg), `adtcore:type="PROG/P"`, `adtcore:type="DDLX/EX"`, 1))
		case r.Method == http.MethodGet && r.URL.Path == ddlxURL+"/source/main":
			if !exists {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_, _ = io.WriteString(w, ddlxSource)
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/packages/"):
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPost && r.URL.Path == "/sap/bc/adt/ddic/ddlx/sources":
			w.WriteHeader(createStatus)
		case strings.Contains(r.URL.Path, "/checkruns"):
			w.Header().Set("Content-Type", "application/vnd.sap.adt.checkmessages+xml")
			_, _ = io.WriteString(w, testEmptyCheckXML)
		case r.Method == http.MethodPost && r.URL.Query().Get("_action") == "LOCK":
			w.Header().Set("Content-Type", "application/vnd.sap.as+xml")
			_, _ = io.WriteString(w, testLockXML)
		default:
			w.WriteHeader(http.StatusOK)
		}
	}
}

func TestDDLXWriteSourceModesAndPackageGate(t *testing.T) {
	for _, tc := range []struct {
		name      string
		mode      WriteSourceMode
		exists    bool
		pkg       string
		status    int
		allowed   bool
		wantMode  string
		wantWrite bool
	}{
		{"create", WriteModeUpsert, false, "$TMP", http.StatusCreated, true, "created", true},
		{"update", WriteModeUpsert, true, "$TMP", http.StatusCreated, true, "updated", true},
		{"forbidden package", WriteModeUpdate, true, "ZOTHER", http.StatusCreated, false, "", false},
		{"create on existing", WriteModeCreate, true, "$TMP", http.StatusConflict, true, "created", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := &adtRecorder{}
			client := newStubbedClient(t, rec, ddlxRoute(rec, tc.pkg, tc.exists, tc.status), WithAllowedPackages("$TMP"))
			result, err := client.WriteSource(context.Background(), "DDLX", "ZC_DEMO", ddlxSource, &WriteSourceOptions{Mode: tc.mode, Package: "$TMP", Description: "Demo"})
			calls := rec.snapshot()
			if !tc.allowed {
				if err == nil || !strings.Contains(err.Error(), "blocked by safety configuration") {
					t.Fatalf("package refusal = %v, result %#v", err, result)
				}
			} else if err != nil {
				t.Fatalf("WriteSource: %v", err)
			}
			if tc.wantMode != "" && (result == nil || result.Mode != tc.wantMode) {
				t.Errorf("result = %#v, want mode %s", result, tc.wantMode)
			}
			wrote := indexOfCall(calls, isSourcePut) >= 0
			if wrote != tc.wantWrite {
				t.Errorf("source PUT = %v, want %v; calls %v; result %#v", wrote, tc.wantWrite, calls, result)
			}
			if !tc.allowed && indexOfCall(calls, isLock) >= 0 {
				t.Errorf("forbidden package reached LOCK: %v", calls)
			}
			if tc.wantWrite && (result == nil || !result.Success) {
				t.Errorf("write failed: %#v; calls %v", result, calls)
			}
		})
	}
}

func TestDDLXUpsertProbeErrorNeverCreates(t *testing.T) {
	for _, status := range []int{http.StatusForbidden, http.StatusInternalServerError} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			rec := &adtRecorder{}
			client := newStubbedClient(t, rec, func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet && r.URL.Path == ddlxURL+"/source/main" {
					w.WriteHeader(status)
					return
				}
				w.WriteHeader(http.StatusOK)
			})
			result, err := client.WriteSource(context.Background(), "DDLX", "ZC_DEMO", ddlxSource, &WriteSourceOptions{Mode: WriteModeUpsert, Package: "$TMP", Description: "Demo"})
			if err != nil || result == nil || !strings.Contains(result.Message, "cannot tell whether") {
				t.Fatalf("result %#v, err %v", result, err)
			}
			for _, call := range rec.snapshot() {
				if call.method != http.MethodGet {
					t.Errorf("probe error reached mutation: %v", call)
				}
			}
		})
	}
}

func TestDDLXReadAndCreateContentType(t *testing.T) {
	rec := &adtRecorder{}
	var contentType, createBody string
	client := newStubbedClient(t, rec, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/sap/bc/adt/ddic/ddlx/sources" {
			contentType = r.Header.Get("Content-Type")
			body, _ := io.ReadAll(r.Body)
			createBody = string(body)
			w.WriteHeader(http.StatusCreated)
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == ddlxURL+"/source/main" {
			_, _ = io.WriteString(w, ddlxSource)
			return
		}
		w.WriteHeader(http.StatusOK)
	})
	source, err := client.GetSource(context.Background(), "DDLX", "ZC_DEMO", nil)
	if err != nil || source != ddlxSource {
		t.Fatalf("GetSource = %q, %v", source, err)
	}
	err = client.CreateObject(context.Background(), CreateObjectOptions{ObjectType: ObjectTypeDDLX, Name: "ZC_DEMO", Description: "Demo", PackageName: "$TMP", MasterLanguage: "DE"})
	if err != nil {
		t.Fatalf("CreateObject: %v", err)
	}
	if contentType != "application/vnd.sap.adt.ddic.ddlx.v1+xml" || !strings.Contains(createBody, `adtcore:language="DE"`) {
		t.Fatalf("create content type %q, body %s", contentType, createBody)
	}
}

func TestDDLXUpdateTransportLockAndUnlockAfterFailure(t *testing.T) {
	rec := &adtRecorder{}
	client := newStubbedClient(t, rec, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && r.URL.Path == ddlxURL+"/source/main" {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		ddlxRoute(rec, "$TMP", true, http.StatusCreated)(w, r)
	}, WithAllowedPackages("$TMP"), WithAllowTransportableEdits())
	result, err := client.WriteSource(context.Background(), "DDLX", "ZC_DEMO", ddlxSource, &WriteSourceOptions{Mode: WriteModeUpdate, Transport: "TRXK900001"})
	if err != nil {
		t.Fatalf("WriteSource: %v", err)
	}
	if result == nil || result.Success || !strings.Contains(result.Message, "Failed to update source") {
		t.Fatalf("result = %#v", result)
	}
	calls := rec.snapshot()
	lockAt := indexOfCall(calls, isLock)
	putAt := indexOfCall(calls, isSourcePut)
	unlockAt := indexOfCall(calls, isUnlock)
	if lockAt < 0 || putAt < 0 || unlockAt < putAt {
		t.Fatalf("missing LOCK, PUT, or cleanup UNLOCK: %v", calls)
	}
	if got := calls[lockAt].query.Get("corrNr"); got != "TRXK900001" {
		t.Fatalf("LOCK corrNr = %q", got)
	}
	assertWindowStateful(t, calls, lockAt, putAt)
}

// A namespaced DDLX name keeps its slashes escaped in the URL, the same as a
// DDLS: an unescaped /DMO/ would address a different resource.
func TestDDLXNamespacedNameIsEscaped(t *testing.T) {
	got := GetObjectURL(ObjectTypeDDLX, "/DMO/C_X", "")
	if want := "/sap/bc/adt/ddic/ddlx/sources/%2Fdmo%2Fc_x"; got != want {
		t.Fatalf("GetObjectURL(DDLX, /DMO/C_X) = %q, want %q", got, want)
	}
}
