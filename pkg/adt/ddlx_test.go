package adt

import (
	"context"
	"encoding/base64"
	"encoding/xml"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
)

const ddlxCollection = "/sap/bc/adt/ddic/ddlx/sources"
const ddlxMediaType = "application/vnd.sap.adt.ddic.ddlx.v1+xml"
const ddlxProcessedCheckXML = `<chkrun:checkRunReports xmlns:chkrun="http://www.sap.com/adt/checkrun"><chkrun:checkReport chkrun:reporter="abapCheckRun" chkrun:status="processed"/></chkrun:checkRunReports>`
const ddlxNotProcessedCheckXML = `<chkrun:checkRunReports xmlns:chkrun="http://www.sap.com/adt/checkrun"><chkrun:checkReport chkrun:reporter="abapCheckRun" chkrun:status="notProcessed" chkrun:statusText="Object was not checked"/></chkrun:checkRunReports>`
const ddlxSyntaxErrorXML = `<chkrun:checkRunReports xmlns:chkrun="http://www.sap.com/adt/checkrun"><chkrun:checkReport chkrun:reporter="abapCheckRun" chkrun:status="processed"><chkrun:checkMessageList><chkrun:checkMessage chkrun:type="E" chkrun:shortText="Invalid annotation"/></chkrun:checkMessageList></chkrun:checkReport></chkrun:checkRunReports>`
const ddlxTestSource = "@Metadata.layer: #CORE\nannotate entity ZC_DEMO with { @UI.lineItem: [{ position: 10 }] ID; }"

func TestDDLXURLsAndSourceSummary(t *testing.T) {
	const name = "/DMO/Z_META"
	const want = ddlxCollection + "/%2Fdmo%2Fz_meta"
	if got := GetObjectURL(ObjectTypeDDLX, name, ""); got != want {
		t.Fatalf("object URL = %q, want %q", got, want)
	}
	client := NewClient("https://example.invalid", "user", "pass")
	if got, err := client.buildObjectURLWithParent(ObjectTypeDDLX, name, ""); err != nil || got != want {
		t.Fatalf("workflow object URL = %q, %v", got, err)
	}
	if got := CanonicalObjectType("ddlx"); got != "DDLX/EX" {
		t.Fatalf("canonical type = %q", got)
	}
	if got, objectName, err := client.ResolveObjectRef("DDLX " + name); err != nil || got != want || objectName != name {
		t.Fatalf("resolved DDLX = %q, %q, %v", got, objectName, err)
	}
	summary := SummarizeSource("DDLX", name, nil, "", ddlxTestSource)
	if summary.URI != want+"/source/main" || summary.SourceHash != SourceHash(ddlxTestSource) {
		t.Fatalf("source summary does not describe a guarded DDLX write: %+v", summary)
	}
}

// Exercise the public workflow, not just the XML builder. A 404 from the
// existence probe must create a shell; a 200 must update without creating.
func TestDDLXWriteSource(t *testing.T) {
	const name = "ZC_DEMO"
	const objectURL = ddlxCollection + "/zc_demo"
	const sourceURL = objectURL + "/source/main"
	for _, tc := range []struct {
		name         string
		exists       bool
		inactiveOnly bool
		mode         WriteSourceMode
	}{
		{"create", false, false, WriteModeCreate},
		{"update", true, false, WriteModeUpdate},
		{"upsert-create", false, false, WriteModeUpsert},
		{"upsert-update", true, false, WriteModeUpsert},
		{"upsert-inactive-shell", true, true, WriteModeUpsert},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := &adtRecorder{}
			checkRequests := 0
			client := newStubbedClient(t, rec, func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == http.MethodGet && r.URL.Path == sourceURL:
					if !tc.exists || tc.inactiveOnly {
						w.WriteHeader(http.StatusNotFound)
						return
					}
					_, _ = io.WriteString(w, ddlxTestSource)
				case r.Method == http.MethodGet && r.URL.Path == objectURL && r.URL.Query().Get("version") == "inactive":
					if !tc.inactiveOnly {
						w.WriteHeader(http.StatusNotFound)
					}
				case strings.Contains(r.URL.Path, "informationsystem/search"):
					_, _ = io.WriteString(w, strings.ReplaceAll(searchXMLFor(objectURL, name, "$TMP"), "PROG/P", "DDLX/EX"))
				case r.Method == http.MethodPost && r.URL.Path == ddlxCollection:
					if r.Header.Get("Content-Type") != ddlxMediaType || r.Header.Get("Accept") != ddlxMediaType {
						t.Errorf("wrong DDLX creation media headers: %v", r.Header)
					}
					var shell struct {
						XMLName     xml.Name
						Name        string `xml:"http://www.sap.com/adt/core name,attr"`
						Type        string `xml:"http://www.sap.com/adt/core type,attr"`
						Description string `xml:"http://www.sap.com/adt/core description,attr"`
						Package     struct {
							Name string `xml:"http://www.sap.com/adt/core name,attr"`
						} `xml:"http://www.sap.com/adt/core packageRef"`
					}
					if err := xml.NewDecoder(r.Body).Decode(&shell); err != nil {
						t.Errorf("invalid creation XML: %v", err)
					} else if shell.XMLName.Space != "http://www.sap.com/adt/ddic/ddlxsources" || shell.XMLName.Local != "ddlxSource" || shell.Name != name || shell.Type != "DDLX/EX" || shell.Package.Name != "$TMP" || shell.Description != "Metadata & UI" {
						t.Errorf("wrong creation XML: %+v", shell)
					}
					if r.URL.Query().Get("corrNr") != "" {
						t.Error("local create unexpectedly requested a transport")
					}
				case strings.Contains(r.URL.Path, "/checkruns"):
					checkRequests++
					version := "inactive"
					if tc.exists && checkRequests == 1 {
						version = "active"
					}
					assertDDLXCheckRequest(t, r, version, ddlxTestSource)
					if tc.inactiveOnly && checkRequests == 1 {
						_, _ = io.WriteString(w, ddlxNotProcessedCheckXML)
						return
					}
					_, _ = io.WriteString(w, ddlxProcessedCheckXML)
				case r.URL.Path == objectURL && r.URL.Query().Get("_action") == "LOCK":
					_, _ = io.WriteString(w, testLockXML)
				case r.Method == http.MethodPut && r.URL.Path == sourceURL:
					body, err := io.ReadAll(r.Body)
					if err != nil || string(body) != ddlxTestSource || r.URL.Query().Get("lockHandle") != "HANDLE-1" {
						t.Errorf("wrong DDLX source PUT: %q, %v, %v", body, err, r.URL.Query())
					}
					if r.URL.Query().Get("corrNr") != "" {
						t.Error("local update unexpectedly requested a transport")
					}
				case r.URL.Path == objectURL && r.URL.Query().Get("_action") == "UNLOCK":
					if r.URL.Query().Get("lockHandle") != "HANDLE-1" {
						t.Error("unlock used the wrong handle")
					}
				case strings.HasSuffix(r.URL.Path, "/activation"):
					body, _ := io.ReadAll(r.Body)
					if !strings.Contains(string(body), objectURL) {
						t.Errorf("activation did not target DDLX: %s", body)
					}
				case strings.HasSuffix(r.URL.Path, "/nodestructure"), strings.Contains(r.URL.Path, "/discovery"):
					w.WriteHeader(http.StatusOK)
				default:
					t.Errorf("unexpected ADT request %s %s", r.Method, r.URL)
					w.WriteHeader(http.StatusNotFound)
				}
			}, WithAllowedPackages("$TMP"), WithTransportChoice("off"))
			result, err := client.WriteSource(context.Background(), "DDLX", name, ddlxTestSource, &WriteSourceOptions{
				Mode: tc.mode, Package: "$TMP", Description: "Metadata & UI",
			})
			if err != nil || result == nil || !result.Success || result.ObjectURL != objectURL {
				t.Fatalf("WriteSource: %+v, %v", result, err)
			}
			calls := rec.snapshot()
			createAt := indexOfCall(calls, func(c wireCall) bool { return c.method == http.MethodPost && c.path == ddlxCollection })
			lockAt, putAt, unlockAt := indexOfCall(calls, isLock), indexOfCall(calls, isSourcePut), indexOfCall(calls, isUnlock)
			activateAt := indexOfCall(calls, func(c wireCall) bool { return c.method == http.MethodPost && strings.HasSuffix(c.path, "/activation") })
			if (createAt >= 0) == tc.exists || lockAt < 0 || (createAt >= 0 && createAt >= lockAt) || putAt <= lockAt || unlockAt <= putAt || activateAt <= unlockAt {
				dumpCalls(t, calls)
				t.Fatal("expected shell creation only for absent object, followed by LOCK, PUT, UNLOCK, activate")
			}
			assertWindowStateful(t, calls, lockAt, unlockAt+1)
		})
	}
}

func TestDDLXUpdateUsesActualPackage(t *testing.T) {
	rec := &adtRecorder{}
	client := newStubbedClient(t, rec, func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "informationsystem/search") {
			// A DDLS and its metadata extension may share a name. Only the
			// DDLX URI is relevant for this mutation's package decision.
			_, _ = io.WriteString(w, `<adtcore:objectReferences xmlns:adtcore="http://www.sap.com/adt/core">
<adtcore:objectReference adtcore:uri="/sap/bc/adt/ddic/ddl/sources/zc_demo" adtcore:type="DDLS/DF" adtcore:name="ZC_DEMO" adtcore:packageName="$TMP"/>
<adtcore:objectReference adtcore:uri="/sap/bc/adt/ddic/ddlx/sources/zc_demo" adtcore:type="DDLX/EX" adtcore:name="ZC_DEMO" adtcore:packageName="ZDENIED"/>
</adtcore:objectReferences>`)
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
	}, WithAllowedPackages("$TMP"), WithTransportChoice("off"))
	_, err := client.WriteSource(context.Background(), "DDLX", "ZC_DEMO", ddlxTestSource, &WriteSourceOptions{
		Mode: WriteModeUpdate, Package: "$TMP",
	})
	if err == nil || !strings.Contains(err.Error(), "ZDENIED") {
		t.Fatalf("update must reject actual forbidden package, got %v", err)
	}
	for _, c := range rec.snapshot() {
		if isLock(c) || isSourcePut(c) {
			t.Errorf("forbidden update made a write: %s", c)
		}
	}
}

func TestDDLXCreateHonorsSafety(t *testing.T) {
	for _, tc := range []struct {
		name    string
		options []Option
		pkg     string
	}{
		{"read-only", []Option{WithReadOnly()}, "$TMP"},
		{"package-denied", []Option{WithAllowedPackages("$TMP")}, "ZDENIED"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := &adtRecorder{}
			client := newStubbedClient(t, rec, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) }, tc.options...)
			if _, err := client.WriteSource(context.Background(), "DDLX", "ZC_DEMO", ddlxTestSource, &WriteSourceOptions{Mode: WriteModeCreate, Package: tc.pkg, Description: "Test"}); err == nil {
				t.Fatal("expected WriteSource safety refusal")
			}
			if err := client.CreateObject(context.Background(), CreateObjectOptions{ObjectType: ObjectTypeDDLX, Name: "ZC_DEMO", PackageName: tc.pkg, Description: "Test"}); err == nil {
				t.Fatal("expected CreateObject safety refusal")
			}
			if calls := rec.snapshot(); len(calls) != 0 {
				t.Fatalf("safety refusal reached SAP: %v", calls)
			}
		})
	}
}

func TestDDLXGetSource(t *testing.T) {
	rec := &adtRecorder{}
	client := newStubbedClient(t, rec, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == ddlxCollection+"/zc_demo/source/main" {
			_, _ = io.WriteString(w, ddlxTestSource)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	})
	got, uri, err := client.GetSourceWithURI(context.Background(), "DDLX", "ZC_DEMO", nil)
	if err != nil || got != ddlxTestSource || uri != ddlxCollection+"/zc_demo/source/main" {
		t.Fatalf("GetSourceWithURI = %q, %q, %v", got, uri, err)
	}
}

// assertDDLXCheckRequest checks the version and the actual proposed source,
// rather than accepting a check of whatever is already stored in SAP.
func assertDDLXCheckRequest(t *testing.T, r *http.Request, version, source string) {
	t.Helper()
	var request struct {
		Object struct {
			URI      string `xml:"http://www.sap.com/adt/core uri,attr"`
			Version  string `xml:"http://www.sap.com/adt/checkrun version,attr"`
			Artifact struct {
				URI     string `xml:"uri,attr"`
				Content string `xml:"content"`
			} `xml:"artifacts>artifact"`
		} `xml:"checkObject"`
	}
	if err := xml.NewDecoder(r.Body).Decode(&request); err != nil {
		t.Errorf("decode check request: %v", err)
		return
	}
	obj := request.Object
	if obj.Version != version || obj.URI != ddlxCollection+"/zc_demo" || obj.Artifact.URI != obj.URI+"/source/main" || obj.Artifact.Content != base64.StdEncoding.EncodeToString([]byte(source)) {
		t.Errorf("unexpected DDLX check request: %+v, want version %s and proposed source", obj, version)
	}
}

func TestDDLXWriteSourceFailuresAndGuardedUpdates(t *testing.T) {
	const name = "ZC_DEMO"
	const objectURL = ddlxCollection + "/zc_demo"
	const sourceURL = objectURL + "/source/main"
	const original = "@Metadata.layer: #CORE\nannotate entity ZC_DEMO with { ID; }"
	for _, tc := range []struct {
		name                                        string
		mode                                        WriteSourceMode
		checkXML                                    string
		expectedHash                                string
		putFails                                    bool
		activationFails                             bool
		readBackDiffers                             bool
		lockTransport                               string
		wantMessage                                 string
		wantLock, wantPut, wantActivate, wantVerify bool
	}{
		{name: "matching hash", expectedHash: SourceHash(original), wantLock: true, wantPut: true, wantActivate: true, wantVerify: true},
		{name: "stale hash", expectedHash: SourceHash("stale"), wantMessage: "SOURCE_DRIFT", wantLock: true},
		{name: "read back differs", expectedHash: SourceHash(original), readBackDiffers: true, wantMessage: "post-write verification differs", wantLock: true, wantPut: true, wantActivate: true, wantVerify: true},
		{name: "create not processed", mode: WriteModeCreate, checkXML: ddlxNotProcessedCheckXML, wantMessage: "notProcessed"},
		{name: "update not processed", checkXML: ddlxNotProcessedCheckXML, wantMessage: "notProcessed"},
		{name: "missing report", checkXML: testEmptyCheckXML, wantMessage: "no report"},
		{name: "missing status", checkXML: strings.Replace(ddlxProcessedCheckXML, ` chkrun:status="processed"`, "", 1), wantMessage: "no status"},
		{name: "create syntax error", mode: WriteModeCreate, checkXML: ddlxSyntaxErrorXML, wantMessage: "syntax errors"},
		{name: "syntax error", checkXML: ddlxSyntaxErrorXML, wantMessage: "syntax errors"},
		{name: "create put failure", mode: WriteModeCreate, putFails: true, wantMessage: "Failed to update source", wantLock: true, wantPut: true},
		{name: "put failure", putFails: true, wantMessage: "Failed to update source", wantLock: true, wantPut: true},
		{name: "activation failure", activationFails: true, wantMessage: "Activation failed", wantLock: true, wantPut: true, wantActivate: true},
		{name: "create transport returned by lock denied", mode: WriteModeCreate, lockTransport: "ED1K900001", wantMessage: "editing transportable objects is disabled", wantLock: true},
		{name: "transport returned by lock denied", lockTransport: "ED1K900001", wantMessage: "editing transportable objects is disabled", wantLock: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mode := tc.mode
			if mode == "" {
				mode = WriteModeUpdate
			}
			var mu sync.Mutex
			stored := original
			activated := false
			checkRequests := 0
			rec := &adtRecorder{}
			client := newStubbedClient(t, rec, func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				switch {
				case strings.Contains(r.URL.Path, "informationsystem/search"):
					_, _ = io.WriteString(w, strings.ReplaceAll(searchXMLFor(objectURL, name, "$TMP"), "PROG/P", "DDLX/EX"))
				case r.Method == http.MethodPost && r.URL.Path == ddlxCollection && mode == WriteModeCreate:
					w.WriteHeader(http.StatusCreated)
				case strings.Contains(r.URL.Path, "/checkruns"):
					checkRequests++
					version := "active"
					if mode == WriteModeCreate || checkRequests > 1 {
						version = "inactive"
					}
					assertDDLXCheckRequest(t, r, version, ddlxTestSource)
					body := tc.checkXML
					if body == "" {
						body = ddlxProcessedCheckXML
					}
					_, _ = io.WriteString(w, body)
				case r.URL.Path == objectURL && r.URL.Query().Get("_action") == "LOCK":
					body := testLockXML
					if tc.lockTransport != "" {
						body = strings.Replace(body, "<IS_LOCAL>X</IS_LOCAL>", "<CORRNR>"+tc.lockTransport+"</CORRNR>", 1)
					}
					_, _ = io.WriteString(w, body)
				case r.Method == http.MethodGet && r.URL.Path == sourceURL:
					if activated && tc.readBackDiffers {
						_, _ = io.WriteString(w, original)
					} else {
						_, _ = io.WriteString(w, stored)
					}
				case r.Method == http.MethodPut && r.URL.Path == sourceURL:
					if tc.putFails {
						w.WriteHeader(http.StatusInternalServerError)
						return
					}
					body, err := io.ReadAll(r.Body)
					if err != nil || string(body) != ddlxTestSource {
						t.Errorf("unexpected PUT: %q, %v", body, err)
					}
					stored = string(body)
				case r.URL.Path == objectURL && r.URL.Query().Get("_action") == "UNLOCK":
					if r.URL.Query().Get("lockHandle") != "HANDLE-1" {
						t.Error("wrong unlock handle")
					}
				case strings.HasSuffix(r.URL.Path, "/activation"):
					if tc.activationFails {
						_, _ = io.WriteString(w, activationFailedRoot)
						return
					}
					activated = true
				case strings.HasSuffix(r.URL.Path, "/nodestructure"), strings.Contains(r.URL.Path, "/discovery"):
					w.WriteHeader(http.StatusOK)
				default:
					t.Errorf("unexpected request %s %s", r.Method, r.URL)
					w.WriteHeader(http.StatusNotFound)
				}
			}, WithAllowedPackages("$TMP"), WithTransportChoice("off"))
			result, err := client.WriteSource(context.Background(), "DDLX", name, ddlxTestSource, &WriteSourceOptions{
				Mode: mode, Package: "$TMP", Description: "Test", ExpectedSourceHash: tc.expectedHash,
			})
			if err != nil || result == nil || result.Success != (tc.wantMessage == "") || !strings.Contains(result.Message, tc.wantMessage) {
				t.Fatalf("WriteSource: %+v, %v; want message %q", result, err, tc.wantMessage)
			}
			if tc.activationFails && (result.Activation == nil || result.Activation.Success || len(result.Activation.Messages) == 0) {
				t.Fatalf("activation failure diagnostics lost: %+v", result)
			}
			if tc.checkXML == ddlxSyntaxErrorXML && (len(result.SyntaxErrors) != 1 || result.SyntaxErrors[0].Severity != "E") {
				t.Fatalf("syntax errors lost: %+v", result)
			}
			calls := rec.snapshot()
			lockAt, putAt, unlockAt := indexOfCall(calls, isLock), indexOfCall(calls, isSourcePut), indexOfCall(calls, isUnlock)
			activateAt := indexOfCall(calls, func(c wireCall) bool { return c.method == http.MethodPost && strings.HasSuffix(c.path, "/activation") })
			if (lockAt >= 0) != tc.wantLock || (putAt >= 0) != tc.wantPut || (unlockAt >= 0) != tc.wantLock || (activateAt >= 0) != tc.wantActivate || (tc.wantLock && unlockAt <= lockAt) || (tc.wantPut && (putAt <= lockAt || putAt >= unlockAt)) || (tc.wantActivate && activateAt <= unlockAt) {
				dumpCalls(t, calls)
				t.Fatal("unexpected lock, PUT, unlock or activation sequence")
			}
			if tc.wantLock {
				assertWindowStateful(t, calls, lockAt, unlockAt+1)
			}
			lockedRead, verifiedRead := false, false
			for i, call := range calls {
				if call.method != http.MethodGet || call.path != sourceURL {
					continue
				}
				if i > lockAt && i < unlockAt && (putAt < 0 || i < putAt) && strings.EqualFold(call.sessionType, "stateful") {
					lockedRead = true
				}
				if activateAt >= 0 && i > activateAt {
					verifiedRead = true
				}
			}
			if lockedRead != (tc.expectedHash != "") || verifiedRead != tc.wantVerify {
				dumpCalls(t, calls)
				t.Fatal("unexpected locked version check or post-activation verification")
			}
			if tc.wantVerify {
				wantVerified := SourceHash(ddlxTestSource)
				if tc.readBackDiffers {
					wantVerified = SourceHash(original)
				}
				if result.ExpectedSourceHash != tc.expectedHash || result.TargetSourceHash != SourceHash(ddlxTestSource) || result.VerifiedSourceHash != wantVerified {
					t.Fatalf("wrong verification hashes: %+v", result)
				}
			}
		})
	}
}

func TestDDLXRejectsExplicitTransportBeforeRequests(t *testing.T) {
	for _, mode := range []WriteSourceMode{WriteModeCreate, WriteModeUpdate, WriteModeUpsert} {
		t.Run(string(mode), func(t *testing.T) {
			rec := &adtRecorder{}
			client := newStubbedClient(t, rec, func(w http.ResponseWriter, r *http.Request) {
				t.Errorf("unexpected request %s", r.URL)
				w.WriteHeader(http.StatusInternalServerError)
			}, WithAllowedPackages("ZDEMO"), WithTransportChoice("off"))
			_, err := client.WriteSource(context.Background(), "DDLX", "ZC_DEMO", ddlxTestSource, &WriteSourceOptions{Mode: mode, Package: "ZDEMO", Description: "Test", Transport: "ED1K900001"})
			if err == nil || !strings.Contains(err.Error(), "editing transportable objects is disabled") {
				t.Fatalf("expected transport refusal: %v", err)
			}
			if calls := rec.snapshot(); len(calls) != 0 {
				t.Fatalf("transport refusal reached SAP: %v", calls)
			}
		})
	}
}
