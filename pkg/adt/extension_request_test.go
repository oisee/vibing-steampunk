package adt

import "testing"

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
