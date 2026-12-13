package mcp

import (
	"archive/zip"
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// deployIncludesZIP builds an abapGit-format archive holding one class with
// a main source, a testclasses include and a locals_imp include.
func deployIncludesZIP(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	files := map[string]string{
		"src/zcl_demo_deploy.clas.abap":             "CLASS zcl_demo_deploy DEFINITION PUBLIC. ENDCLASS. CLASS zcl_demo_deploy IMPLEMENTATION. ENDCLASS.",
		"src/zcl_demo_deploy.clas.testclasses.abap": "CLASS ltcl_demo DEFINITION FOR TESTING. ENDCLASS. CLASS ltcl_demo IMPLEMENTATION. ENDCLASS.",
		"src/zcl_demo_deploy.clas.locals_imp.abap":  "CLASS lcl_helper DEFINITION. ENDCLASS. CLASS lcl_helper IMPLEMENTATION. ENDCLASS.",
		"src/zcl_demo_deploy.clas.xml":              "<abapGit><DESCRIPT>Demo deploy</DESCRIPT></abapGit>",
	}
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

type deployCall struct {
	method, path, action, session, body string
}

// newDeployIncludesServer fakes ADT for deploy_zip. The testclasses include
// answers 404 to its first PUT, as for a class that has none yet. failPath,
// when set, answers 500 to every PUT on that path.
func newDeployIncludesServer(t *testing.T, failPath string) (*Server, func() []deployCall) {
	t.Helper()
	var mu sync.Mutex
	var calls []deployCall
	testPuts := 0
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-CSRF-Token", "t")
		var body bytes.Buffer
		_, _ = body.ReadFrom(r.Body)
		mu.Lock()
		calls = append(calls, deployCall{r.Method, r.URL.EscapedPath(), r.URL.Query().Get("_action"), r.Header.Get("X-sap-adt-sessiontype"), body.String()})
		mu.Unlock()
		switch {
		case r.Method == http.MethodPost && r.URL.Query().Get("_action") == "LOCK":
			w.Header().Set("Content-Type", "application/vnd.sap.as+xml")
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?>
<asx:abap xmlns:asx="http://www.sap.com/abapxml" version="1.0"><asx:values><DATA>
<LOCK_HANDLE>HANDLE-1</LOCK_HANDLE><MODIFICATION_SUPPORT>Modification</MODIFICATION_SUPPORT>
</DATA></asx:values></asx:abap>`))
			return
		case r.Method == http.MethodPut && failPath != "" && r.URL.EscapedPath() == failPath:
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("include save failed"))
			return
		case r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/includes/testclasses"):
			mu.Lock()
			testPuts++
			first := testPuts == 1
			mu.Unlock()
			if first {
				w.WriteHeader(http.StatusNotFound)
				return
			}
		}
		w.Header().Set("Content-Type", "application/xml")
		_, _ = w.Write([]byte(fakeEmptyXML))
	}))
	t.Cleanup(ts.Close)
	s := NewServer(&Config{BaseURL: ts.URL, Username: "u", Password: "p", Client: "001", Language: "EN", Mode: "expert"})
	return s, func() []deployCall {
		mu.Lock()
		defer mu.Unlock()
		return append([]deployCall(nil), calls...)
	}
}

// lockWindow returns the requests sent between the class's LOCK and its
// UNLOCK.
func lockWindow(t *testing.T, calls []deployCall) []deployCall {
	t.Helper()
	start, end := -1, -1
	for i, c := range calls {
		if c.action == "LOCK" && start < 0 {
			start = i
		}
		if c.action == "UNLOCK" && start >= 0 {
			end = i
			break
		}
	}
	if start < 0 || end < 0 {
		t.Fatalf("no LOCK ... UNLOCK pair; calls=%+v", calls)
	}
	return calls[start+1 : end]
}

const classURLPrefix = "/sap/bc/adt/oo/classes/zcl_demo_deploy"

func TestDeployZipWritesClassIncludesUnderTheLock(t *testing.T) {
	s, snapshot := newDeployIncludesServer(t, "")
	res, err := s.deployZipArchive(context.Background(), "test.zip", "$ZDEMO", deployIncludesZIP(t), false, "", "")
	if err != nil {
		t.Fatal(err)
	}
	text := resultText(res)

	calls := snapshot()
	locks := 0
	for _, c := range calls {
		if c.action == "LOCK" {
			locks++
		}
	}
	if locks != 1 {
		t.Fatalf("LOCK sent %d times, want once for the class and all its includes; calls=%+v", locks, calls)
	}

	window := lockWindow(t, calls)
	var puts []string
	createdTest := false
	for _, c := range window {
		if c.session != "stateful" {
			t.Errorf("stateless request %s %s inside the lock window (#91)", c.method, c.path)
		}
		switch c.method {
		case http.MethodPut:
			if !strings.Contains(c.path, "?") && !strings.HasPrefix(strings.ToLower(c.path), classURLPrefix) {
				t.Errorf("PUT outside the class: %s", c.path)
			}
			puts = append(puts, strings.ToLower(c.path))
		case http.MethodPost:
			if strings.HasSuffix(strings.ToLower(c.path), "/includes") && strings.Contains(c.body, `includeType="testclasses"`) {
				createdTest = true
			}
		}
	}
	want := map[string]bool{
		classURLPrefix + "/source/main":              false,
		classURLPrefix + "/includes/implementations": false,
		classURLPrefix + "/includes/testclasses":     false,
	}
	for _, p := range puts {
		if _, ok := want[p]; ok {
			want[p] = true
		}
	}
	for p, seen := range want {
		if !seen {
			t.Errorf("no PUT to %s inside the lock window; PUTs=%v", p, puts)
		}
	}
	if !createdTest {
		t.Errorf("the missing testclasses include was not created under the lock; window=%+v", window)
	}
	if !strings.Contains(text, "ok [written: main,locals_imp,testclasses]") {
		t.Errorf("result does not list the includes written: %s", text)
	}
	if !strings.Contains(text, "1 uploaded, 0 failed") {
		t.Errorf("summary: %s", text)
	}
}

func TestDeployZipReportsAFailedClassInclude(t *testing.T) {
	s, snapshot := newDeployIncludesServer(t, "/sap/bc/adt/oo/classes/ZCL_DEMO_DEPLOY/includes/implementations")
	res, err := s.deployZipArchive(context.Background(), "test.zip", "$ZDEMO", deployIncludesZIP(t), false, "", "")
	if err != nil {
		t.Fatal(err)
	}
	text := resultText(res)
	if !strings.Contains(text, "PARTIAL [written: main,testclasses]") {
		t.Errorf("a failed include is not reported on the class line: %s", text)
	}
	if !strings.Contains(text, "ZCL_DEMO_DEPLOY: include locals_imp (implementations) not written") {
		t.Errorf("the failed include is missing from the failures: %s", text)
	}
	if !strings.Contains(text, "0 uploaded, 1 failed") {
		t.Errorf("a class with a failed include counted as uploaded: %s", text)
	}
	unlocked := false
	for _, c := range snapshot() {
		if c.action == "UNLOCK" {
			unlocked = true
		}
	}
	if !unlocked {
		t.Errorf("the class lock was not released after a failed include")
	}
}
