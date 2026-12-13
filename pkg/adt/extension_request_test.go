package adt

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestCheckExtensionPath(t *testing.T) {
	for _, p := range []string{"/sap/bc/adt/programs/programs/zdemo", "/sap/bc/adt/programs/programs/%2fns%2fprog/source/main", "/sap/bc/adt/discovery/"} {
		if err := CheckExtensionPath(p); err != nil {
			t.Errorf("%q refused: %v", p, err)
		}
	}
	for _, p := range []string{"", "sap/bc/adt/x", "/sap/opu/odata/x", "/sap/bc/adt/../../sap/opu", "/sap/bc/adt/./x", "/sap/bc/adt//x",
		"/sap/bc/adt/x?sap-client=000", "/sap/bc/adt/x#f", "/sap/bc/adt/%2E%2E/x", "/sap/bc/adt/x\\..\\y", "//evil.example/sap/bc/adt/x", "http://evil.example/sap/bc/adt/x"} {
		if err := CheckExtensionPath(p); err == nil {
			t.Errorf("%q accepted", p)
		}
	}
}

// A context marked "package already checked" for the object must not let an
// extension's write skip its own package lookup.
func TestExtensionRequestIgnoresAPackageCheckedMark(t *testing.T) {
	rec := &adtRecorder{}
	client := newStubbedClient(t, rec, func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "informationsystem/search") {
			_, _ = io.WriteString(w, searchXMLFor("/sap/bc/adt/programs/programs/zdemo_other", "ZDEMO_OTHER", "ZDEMO_PROD"))
			return
		}
		w.WriteHeader(http.StatusOK)
	}, WithAllowedPackages("$TMP"))
	const obj = "/sap/bc/adt/programs/programs/zdemo_other"
	ctx := withMutationPackageChecked(context.Background(), obj)
	_, err := client.ExtensionRequest(ctx, http.MethodPut, obj+"/source/main", nil, "", "text/plain", []byte("REPORT x."), false,
		&MutationContext{Op: OpUpdate, OpName: "extension test", ObjectURL: obj})
	if err == nil {
		t.Fatal("a forged mark let the write past the package gate")
	}
	for _, c := range rec.snapshot() {
		if c.method == http.MethodPut {
			t.Errorf("refused write sent %s", c)
		}
	}
}
