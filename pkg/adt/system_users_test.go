package adt

import (
	"context"
	"io"
	"net/http"
	"reflect"
	"testing"
)

func TestListSystemUsers(t *testing.T) {
	rec := &adtRecorder{}
	accept := ""
	client := newStubbedClient(t, rec, func(w http.ResponseWriter, r *http.Request) {
		accept = r.Header.Get("Accept")
		_, _ = io.WriteString(w, `<?xml version="1.0" encoding="utf-8"?><atom:feed xmlns:atom="http://www.w3.org/2005/Atom"><atom:title>Users</atom:title>`+
			`<atom:entry><atom:id>TESTUSER</atom:id><atom:title>Test &amp; User</atom:title></atom:entry>`+
			`<atom:entry><atom:id>0001</atom:id><atom:title/></atom:entry></atom:feed>`)
	})

	users, err := client.ListSystemUsers(context.Background(), "T*", 5)
	want := []SystemUser{{ID: "TESTUSER", Name: "Test & User"}, {ID: "0001"}}
	if err != nil || !reflect.DeepEqual(users, want) {
		t.Errorf("users = %+v, %v; want %+v", users, err, want)
	}
	if _, err := client.ListSystemUsers(context.Background(), "", 0); err != nil {
		t.Fatal(err)
	}

	first, second := rec.calls[0], rec.calls[1]
	if first.method != http.MethodGet || first.path != "/sap/bc/adt/system/users" || accept != "application/atom+xml;type=feed" {
		t.Errorf("sent %s %s, Accept %q", first.method, first.path, accept)
	}
	if first.query.Get("querystring") != "T*" || first.query.Get("maxcount") != "5" {
		t.Errorf("query = %v", first.query)
	}
	if second.query.Has("querystring") || second.query.Has("maxcount") {
		t.Errorf("empty parameters were sent: %v", second.query)
	}
}

func TestListSystemUsersRefused(t *testing.T) {
	client := newStubbedClient(t, &adtRecorder{}, func(http.ResponseWriter, *http.Request) {
		t.Error("a refused read reached SAP")
	})
	client.config.Safety.DisallowedOps = "R"
	if _, err := client.ListSystemUsers(context.Background(), "", 0); err == nil {
		t.Error("disallowed reads must be refused")
	}
}
