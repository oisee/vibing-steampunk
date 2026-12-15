package adt

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

func fmCreateClient(t *testing.T, mock *mockTransportClient) *Client {
	t.Helper()
	cfg := NewConfig("https://sap.example.com:44300", "TESTUSER", "secret", WithAllowedPackages("$ZDEMO"))
	return NewClientWithTransport(cfg, NewTransportWithClient(cfg, mock))
}

func fmPOSTs(mock *mockTransportClient) int {
	n := 0
	for _, r := range mock.requests {
		if r.Method == http.MethodPost && strings.Contains(r.URL.Path, "/fmodules") {
			n++
		}
	}
	return n
}

// The module names an allowed package, but its group is in a foreign one:
// the group is what SAP writes, so the create is refused before the POST.
func TestCreateObject_FunctionModuleInForeignGroupIsRefused(t *testing.T) {
	mock := &mockTransportClient{responses: map[string]*http.Response{
		"search":    newSearchResponse("/sap/bc/adt/functions/groups/zdemo_foreign", "FUGR/F", "ZDEMO_FOREIGN", "ZDEMO_PROD"),
		"discovery": newTestResponse("OK"),
	}}
	err := fmCreateClient(t, mock).CreateObject(context.Background(), CreateObjectOptions{
		ObjectType:  ObjectTypeFunctionMod,
		Name:        "Z_DEMO_FM",
		PackageName: "$ZDEMO",
		ParentName:  "ZDEMO_FOREIGN",
	})
	if err == nil || !strings.Contains(err.Error(), "ZDEMO_PROD") {
		t.Fatalf("err = %v, want a refusal naming the group's package", err)
	}
	if n := fmPOSTs(mock); n != 0 {
		t.Fatalf("%d create POSTs sent after the refusal", n)
	}
}

// A group whose package does not resolve fails closed, and so does a module
// that names no group.
func TestCreateObject_FunctionModuleGroupUnresolvedFailsClosed(t *testing.T) {
	for _, parent := range []string{"ZDEMO_MISSING", ""} {
		mock := &mockTransportClient{responses: map[string]*http.Response{
			"search":    newTestResponse(`<?xml version="1.0" encoding="UTF-8"?><adtcore:objectReferences xmlns:adtcore="http://www.sap.com/adt/core"/>`),
			"discovery": newTestResponse("OK"),
		}}
		err := fmCreateClient(t, mock).CreateObject(context.Background(), CreateObjectOptions{
			ObjectType:  ObjectTypeFunctionMod,
			Name:        "Z_DEMO_FM",
			PackageName: "$ZDEMO",
			ParentName:  parent,
		})
		if err == nil || !strings.Contains(err.Error(), "function group") {
			t.Fatalf("parent %q: err = %v, want the group gate to refuse", parent, err)
		}
		if n := fmPOSTs(mock); n != 0 {
			t.Fatalf("parent %q: %d create POSTs sent", parent, n)
		}
	}
}

func TestCheckCreateParentPackage_AllowedGroupPasses(t *testing.T) {
	mock := &mockTransportClient{responses: map[string]*http.Response{
		"search":    newSearchResponse("/sap/bc/adt/functions/groups/zdemo_group", "FUGR/F", "ZDEMO_GROUP", "$ZDEMO"),
		"discovery": newTestResponse("OK"),
	}}
	if err := fmCreateClient(t, mock).checkCreateParentPackage(context.Background(), CreateObjectOptions{
		ObjectType: ObjectTypeFunctionMod, Name: "Z_DEMO_FM", PackageName: "$ZDEMO", ParentName: "ZDEMO_GROUP",
	}); err != nil {
		t.Fatalf("allowed group refused: %v", err)
	}
}
