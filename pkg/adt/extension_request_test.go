package adt

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestCheckExtensionPath(t *testing.T) {
	for _, p := range []string{"/sap/bc/adt/programs/programs/zdemo", "/sap/bc/adt/programs/programs/%2fns%2fprog/source/main", "/sap/bc/adt/discovery/", "/sap/bc/adt/programs/programs/%2FNS%2Fprog", "/sap/bc/adt/programs/includes/zcl_demo=====ccau", "/sap/bc/adt/packages/$zdemo"} {
		if err := CheckExtensionPath(p); err != nil {
			t.Errorf("%q refused: %v", p, err)
		}
	}
	for _, p := range []string{"", "sap/bc/adt/x", "/sap/opu/odata/x", "/sap/bc/adt/../../sap/opu", "/sap/bc/adt/./x", "/sap/bc/adt//x",
		"/sap/bc/adt/x?sap-client=000", "/sap/bc/adt/x#f", "/sap/bc/adt/%2E%2E/x", "/sap/bc/adt/x\\..\\y", "/sap/bc/adt/x\x00", "/sap/bc/adt/x%00",
		"/sap/bc/adt/%63ts/transportrequests", "/sap/bc/adt/x%41", "/sap/bc/adt/x%2", "/sap/bc/adt/x%", "/sap/bc/adt/x%2f%3c",
		"//evil.example/sap/bc/adt/x", "http://evil.example/sap/bc/adt/x",
		// %2f decodes to "/": a dot segment behind it is a dot segment.
		"/sap/bc/adt/abapsource/codecompletion/..%2f../activation/runs", "/sap/bc/adt/x/..%2F..%2Fcts", "/sap/bc/adt/x%2f..",
		"/sap/bc/adt/x%2f.%2fy", "/sap/bc/adt/x/%2e%2e/y", "/sap/bc/adt/x/%2e./y", "/sap/bc/adt/x/.%2e/y", "/sap/bc/adt/x%2f%2e%2e%2fy",
		"/sap/bc/adt/abapsource/codecompletion/..;x/..;x/activation/runs", "/sap/bc/adt/cts;x/transportrequests", "/sap/bc/adt/x;y", "/sap/bc/adt/x,y", "/sap/bc/adt/x y", "/sap/bc/adt/x+y", "/sap/bc/adt/x@y", "/sap/bc/adt/x:y", "/sap/bc/adt/x\u00e9"} {
		if err := CheckExtensionPath(p); err == nil {
			t.Errorf("%q accepted", p)
		}
	}
}

func TestExtensionRequestRefusesWrites(t *testing.T) {
	rec := &adtRecorder{}
	client := newStubbedClient(t, rec, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	for _, m := range []string{http.MethodPut, http.MethodDelete, http.MethodPatch} {
		if _, err := client.ExtensionRequest(context.Background(), m, "/sap/bc/adt/programs/programs/zdemo", nil, "", "", nil, false); err == nil {
			t.Errorf("%s accepted", m)
		}
	}
	if got := rec.snapshot(); len(got) != 0 {
		t.Errorf("refused requests sent %v", got)
	}
}

// ActivateGated runs the package gate (Activate alone does not), and a
// "package already checked" mark is dropped by WithoutMutationMarks.
func TestActivateGatedChecksThePackage(t *testing.T) {
	rec := &adtRecorder{}
	client := newStubbedClient(t, rec, func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "informationsystem/search") {
			_, _ = io.WriteString(w, searchXMLFor("/sap/bc/adt/programs/programs/zdemo_other", "ZDEMO_OTHER", "ZDEMO_PROD"))
			return
		}
		w.WriteHeader(http.StatusOK)
	}, WithAllowedPackages("$TMP"))
	const obj = "/sap/bc/adt/programs/programs/zdemo_other"
	for name, ctx := range map[string]context.Context{
		"plain":       context.Background(),
		"forged mark": WithoutMutationMarks(withMutationPackageChecked(context.Background(), obj)),
	} {
		if _, err := client.ActivateGated(ctx, obj, "ZDEMO_OTHER"); err == nil {
			t.Errorf("%s: activation outside the allowlist accepted", name)
		}
	}
	for _, c := range rec.snapshot() {
		if strings.Contains(c.path, "activation") {
			t.Errorf("refused activation sent %s", c)
		}
	}
}
