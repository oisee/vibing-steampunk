package adt

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"
)

// A feed as SAP sends it, cut to one trace file, with neutral names.
const traceRequestFeed = `<?xml version="1.0" encoding="utf-8"?><atom:feed xmlns:atom="http://www.w3.org/2005/Atom"><atom:contributor trc:role="orgination" xmlns:trc="http://www.sap.com/adt/runtime/traces/abaptraces"><atom:name>SYS</atom:name></atom:contributor><atom:title>ABAP Trace Requests SYS</atom:title><atom:updated>2023-11-06T09:44:47Z</atom:updated><atom:entry xml:lang="EN"><atom:author trc:role="admin" xmlns:trc="http://www.sap.com/adt/runtime/traces/abaptraces"><atom:name>ADMIN</atom:name></atom:author><atom:author trc:role="trace" xmlns:trc="http://www.sap.com/adt/runtime/traces/abaptraces"><atom:name>TESTUSER</atom:name></atom:author><atom:content type="application/atom+xml" src="/sap/bc/adt/runtime/traces/abaptraces/requests/host_sys_00%2c1%2c20231103000153"/><atom:id>/sap/bc/adt/runtime/traces/abaptraces/requests/host_sys_00%2c1%2c20231103000153</atom:id><atom:link href="/sap/bc/adt/runtime/traces/abaptraces/host_sys_00%2cAT000020.DAT" rel="http://www.sap.com/adt/relations/runtime/traces/abaptraces/tracefile" type="application/atom+xml" title="03.11.2023/00:02:09/HTTP"/><atom:published>2023-11-03T00:01:53Z</atom:published><atom:title>HTTP</atom:title><atom:updated>2023-11-03T00:01:53Z</atom:updated><trc:extendedData xmlns:trc="http://www.sap.com/adt/runtime/traces/abaptraces"><trc:host>host</trc:host><trc:requestIndex>1</trc:requestIndex><trc:client trc:role="admin">100</trc:client><trc:client trc:role="trace">100</trc:client><trc:description>HTTP</trc:description><trc:isAggregated>false</trc:isAggregated><trc:expires>2023-11-03T00:59:58Z</trc:expires><trc:processType trc:processTypeId="/sap/bc/adt/runtime/traces/abaptraces/processtypes/http"/><trc:object trc:objectTypeId="/sap/bc/adt/runtime/traces/abaptraces/objecttypes/url"/><trc:executions trc:maximal="3" trc:completed="1"/></trc:extendedData></atom:entry></atom:feed>`

func TestTraceRequests(t *testing.T) {
	const parametersURI = "/sap/bc/adt/runtime/traces/abaptraces/parameters/0123"
	var parameters, deleted string
	var created, listed url.Values
	client := newStubbedClient(t, &adtRecorder{}, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == abapTracesPath+"/parameters":
			b, _ := io.ReadAll(r.Body)
			parameters = string(b)
			w.Header().Set("Location", parametersURI)
		case r.Method == http.MethodPost && r.URL.Path == traceRequestsPath:
			created = r.URL.Query()
			_, _ = io.WriteString(w, traceRequestFeed)
		case r.Method == http.MethodGet && r.URL.Path == traceRequestsPath:
			listed = r.URL.Query()
			_, _ = io.WriteString(w, traceRequestFeed)
		case r.Method == http.MethodDelete:
			deleted = r.URL.Path
		}
	})
	ctx := context.Background()

	requests, err := client.ListTraceRequests(ctx, "")
	want := []TraceRequest{{
		ID: "host_sys_00%2c1%2c20231103000153", Description: "HTTP", User: "TESTUSER", ProcessType: "http", ObjectType: "url",
		Created: "2023-11-03T00:01:53Z", Expires: "2023-11-03T00:59:58Z", Executions: 3, Completed: 1,
		Traces: []string{"host_sys_00%2cAT000020.DAT"},
	}}
	if err != nil || !reflect.DeepEqual(requests, want) || listed.Get("user") != "TESTUSER" {
		t.Errorf("requests = %+v, %v; query %v", requests, err, listed)
	}

	if _, err := client.CreateTraceRequest(ctx, CreateTraceRequestOptions{ProcessType: "rfc", Executions: 3, SQLTrace: true}); err != nil {
		t.Fatal(err)
	}
	for key, value := range map[string]string{
		"server": "*", "traceUser": "TESTUSER", "traceClient": "001", "maximalExecutions": "3", "parametersId": parametersURI,
		"processType": abapTracesPath + "/processtypes/rfc", "objectType": abapTracesPath + "/objecttypes/functionmodule",
	} {
		if created.Get(key) != value {
			t.Errorf("%s = %q, want %q", key, created.Get(key), value)
		}
	}
	if at, err := time.Parse("2006-01-02T15:04:05Z", created.Get("expires")); err != nil || time.Until(at) > time.Hour {
		t.Errorf("expires = %q", created.Get("expires"))
	}
	if !strings.Contains(parameters, `<trc:aggregate value="true">`) || !strings.Contains(parameters, `<trc:sqlTrace value="true">`) {
		t.Errorf("parameters = %s", parameters)
	}

	if err := client.DeleteTraceRequest(ctx, requests[0].ID); err != nil || deleted != traceRequestsPath+"/host_sys_00,1,20231103000153" {
		t.Errorf("deleted %q, %v", deleted, err)
	}
}

func TestTraceRequestRefusals(t *testing.T) {
	rec := &adtRecorder{}
	nothing := func(http.ResponseWriter, *http.Request) { t.Error("a refused request reached SAP") }
	ctx := context.Background()

	client := newStubbedClient(t, rec, nothing)
	for _, opts := range []CreateTraceRequestOptions{{ProcessType: "HTTP", ObjectType: "REPORT"}, {ProcessType: "UPDATE"}} {
		if _, err := client.CreateTraceRequest(ctx, opts); err == nil {
			t.Errorf("%+v must be refused", opts)
		}
	}
	readOnly := newStubbedClient(t, rec, nothing, WithReadOnly())
	if _, err := readOnly.CreateTraceRequest(ctx, CreateTraceRequestOptions{}); err == nil {
		t.Error("--read-only must refuse a trace request")
	}
}
