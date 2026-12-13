package adt

import "testing"

// A local package comes back from ADT search as /packages/%24zdemo. That URL
// must keep passing the gate's URL check; other escapes must not.
func TestValidateGatedObjectURLAllowsDollarEscapeOnly(t *testing.T) {
	for _, ok := range []string{
		"/sap/bc/adt/packages/%24zdemo",
		"/sap/bc/adt/packages/%24ZDEMO",
		"/sap/bc/adt/oo/classes/%2fdmo%2fcl_x",
	} {
		if err := validateGatedObjectURL(ok); err != nil {
			t.Errorf("%s refused: %v", ok, err)
		}
	}
	for _, bad := range []string{
		"/sap/bc/adt/oo/classes/zcl_ok/includes/%2e%2e/x",
		"/sap/bc/adt/packages/%25zdemo",
		"/sap/bc/adt/packages/%2",
		"/sap/bc/adt/programs/programs/zx%2f..%2fzy",
	} {
		if err := validateGatedObjectURL(bad); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
}

func TestEscapeXMLKeepsAttributeWhitespace(t *testing.T) {
	if got, want := escapeXML("a\nb\tc\rd"), "a&#xA;b&#x9;c&#xD;d"; got != want {
		t.Fatalf("escapeXML = %q, want %q", got, want)
	}
}
