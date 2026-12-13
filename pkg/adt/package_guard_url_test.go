package adt

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

func gatedURLClient(mock *mockTransportClient) *Client {
	cfg := NewConfig("https://sap.example.com:44300", "TESTUSER", "secret", WithAllowedPackages("$ZDEMO"))
	return NewClientWithTransport(cfg, NewTransportWithClient(cfg, mock))
}

// The search answers that ZCL_DEMO_OK is in an allowed package, so a URL the
// gate normalizes to ZCL_DEMO_OK would pass. Each of these must be refused
// before anything is sent.
func TestCheckMutation_RefusesURLsTheGateWouldMisread(t *testing.T) {
	bad := []string{
		"/sap/bc/adt/oo/classes/zcl_demo_ok/includes/%2e%2e/%2e%2e/%2e%2e/programs/programs/zdemo_prod",
		"/sap/bc/adt/oo/classes/zcl_demo_ok/includes/%2E%2E/%2E%2E/%2E%2E/programs/programs/zdemo_prod",
		"/sap/bc/adt/oo/classes/zcl_demo_ok/includes/../../../programs/programs/zdemo_prod",
		"/sap/bc/adt/oo/classes/zcl_demo_ok/includes/./x",
		"/sap/bc/adt/oo/classes/zcl_demo_ok%2f..%2f..%2fprograms%2fprograms%2fzdemo_prod",
		`/sap/bc/adt/oo/classes/zcl_demo_ok/includes/..\..\zdemo_prod`,
		"/sap/bc/adt/oo/classes/zcl_demo_ok/includes/%252e%252e/zdemo_prod",
		"/sap/bc/adt/oo/classes/zcl_demo_ok/includes/%5c",
		`/sap/bc/adt/oo/classes/zcl_demo_ok"/>`,
		"/sap/bc/adt/oo/classes/zcl_demo_ok/<x>",
		"/sap/bc/adt/oo/classes/zcl_demo_ok&x",
		"/sap/bc/adt/oo/classes/zcl_demo_ok%",
		"/sap/bc/adt/oo/classes/zcl_demo_ok%2",
		"/sap/bc/adt/oo/classes/zcl_demo_ok\n",
	}
	for _, u := range bad {
		mock := &mockTransportClient{responses: map[string]*http.Response{
			"search":    newSearchResponse("/sap/bc/adt/oo/classes/zcl_demo_ok", "CLAS/OC", "ZCL_DEMO_OK", "$ZDEMO"),
			"discovery": newTestResponse("OK"),
		}}
		c := gatedURLClient(mock)
		// Marked as already checked: the refusal must come before the skip.
		ctx := withMutationPackageChecked(context.Background(), "/sap/bc/adt/oo/classes/zcl_demo_ok")
		err := c.checkMutation(ctx, MutationContext{Op: OpUpdate, OpName: "EditSource", ObjectURL: u})
		if err == nil || !strings.Contains(err.Error(), "refused by the package gate") {
			t.Errorf("%q: err = %v, want a refusal", u, err)
		}
		if len(mock.requests) != 0 {
			t.Errorf("%q: %d requests sent before the refusal", u, len(mock.requests))
		}
		if err := c.checkObjectPackageSafety(context.Background(), u, false); err == nil {
			t.Errorf("%q: checkObjectPackageSafety passed", u)
		}
	}
}

// Namespaced objects are addressed with %2f and must still resolve.
func TestCheckMutation_NamespacedURLsStillPass(t *testing.T) {
	good := []struct{ url, hit string }{
		{"/sap/bc/adt/oo/classes/%2fdmo%2fcl_demo/source/main", "/sap/bc/adt/oo/classes/%2fdmo%2fcl_demo"},
		{"/sap/bc/adt/oo/classes/%2FDMO%2FCL_DEMO/includes/testclasses", "/sap/bc/adt/oo/classes/%2fdmo%2fcl_demo"},
		{"/sap/bc/adt/programs/includes/zdemo_include", "/sap/bc/adt/programs/includes/zdemo_include"},
		{"/sap/bc/adt/functions/groups/zdemo/fmodules/z_demo_fm", "/sap/bc/adt/functions/groups/zdemo/fmodules/z_demo_fm"},
	}
	for _, g := range good {
		mock := &mockTransportClient{responses: map[string]*http.Response{
			"search":    newSearchResponse(g.hit, "CLAS/OC", "X", "$ZDEMO"),
			"discovery": newTestResponse("OK"),
		}}
		if err := validateGatedObjectURL(g.url); err != nil {
			t.Errorf("%q: %v", g.url, err)
			continue
		}
		if err := gatedURLClient(mock).checkMutation(context.Background(), MutationContext{Op: OpUpdate, OpName: "EditSource", ObjectURL: g.url}); err != nil {
			t.Errorf("%q: %v", g.url, err)
		}
	}
}
