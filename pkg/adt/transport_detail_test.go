package adt

import (
	"context"
	"reflect"
	"strings"
	"testing"
)

const transportDetailRoot = `<tm:root xmlns:tm="http://www.sap.com/cts/adt/tm">`
const transportDetailRequest = `
<tm:request tm:number="TR-EXAMPLE" tm:owner="TESTUSER" tm:desc="Demo request"
            tm:source_client="001" tm:lastchanged_timestamp="20261218101000">
  <tm:abap_object tm:pgmid="R3TR" tm:type="TABU" tm:name="ZDEMO_OWN" tm:wbtype="TABU/T"
                  tm:obj_info="Request entry" tm:position="3"/>
  <tm:all_objects>
    <tm:abap_object tm:pgmid="R3TR" tm:type="CLAS" tm:name="ZCL_DEMO_AGGREGATE" tm:wbtype="CLAS/OC"
                    tm:obj_info="Aggregate entry" tm:position="7"/>
  </tm:all_objects>
  <tm:task tm:number="TR-EXAMPLE-TASK" tm:parent="TR-EXAMPLE" tm:owner="TESTUSER"
           tm:type="S" tm:status="R" tm:status_text="Released" tm:desc="Demo task">
    <tm:abap_object tm:pgmid="LIMU" tm:type="REPT" tm:name="ZDEMO_TASK" tm:wbtype="PROG/P"
                    tm:obj_info="Task entry" tm:position="11"/>
  </tm:task>
</tm:request>`
const transportDetailOrganizer = transportDetailRoot + `
  <tm:workbench>
    <tm:modifiable>
      <tm:request tm:number="TR-EXAMPLE-OTHER" tm:desc="Unrelated request"/>
    </tm:modifiable>
  </tm:workbench>
  <tm:customizing>
    <tm:target tm:name="/ZDEMO/" tm:desc="Demo target">
      <tm:released>` + transportDetailRequest + `</tm:released>
    </tm:target>
  </tm:customizing>
</tm:root>`

func TestGetTransportDetailObjects(t *testing.T) {
	direct := strings.Replace(transportDetailRequest, "<tm:request ",
		`<tm:request tm:type="W" tm:status="R" tm:status_text="Released" tm:target="/ZDEMO/" tm:target_desc="Demo target" `, 1)
	want := &TransportDetails{
		TransportSummary: TransportSummary{
			Number: "TR-EXAMPLE", Owner: "TESTUSER", Description: "Demo request",
			Type: "W", Status: "R", StatusText: "Released", Target: "/ZDEMO/",
			TargetDesc: "Demo target", ChangedAt: "20261218101000", Client: "001",
		},
		Objects: []TransportObjectV2{
			{PgmID: "R3TR", Type: "CLAS", Name: "ZCL_DEMO_AGGREGATE", WBType: "CLAS/OC", Info: "Aggregate entry", Position: 7},
		},
		RequestObjects: []TransportObjectV2{
			{PgmID: "R3TR", Type: "TABU", Name: "ZDEMO_OWN", WBType: "TABU/T", Info: "Request entry", Position: 3},
		},
		Tasks: []TransportTaskV2{
			{
				Number: "TR-EXAMPLE-TASK", Parent: "TR-EXAMPLE", Owner: "TESTUSER", Description: "Demo task",
				Type: "S", Status: "R", StatusText: "Released",
				Objects: []TransportObjectV2{
					{PgmID: "LIMU", Type: "REPT", Name: "ZDEMO_TASK", WBType: "PROG/P", Info: "Task entry", Position: 11},
				},
			},
		},
	}

	for _, tc := range []struct {
		name string
		body string
	}{
		{"nested with unrelated request first", transportDetailOrganizer},
		{"direct detail", transportDetailRoot + direct + "</tm:root>"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := newTransportTestClient(t, map[string][]string{
				"/sap/bc/adt/cts/transportrequests/TR-EXAMPLE": {tc.body},
			})
			got, err := c.GetTransport(context.Background(), "tr-example")
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("details = %+v, want %+v", got, want)
			}
		})
	}
}

func TestGetTransportDetailNumberMismatch(t *testing.T) {
	for _, tc := range []struct {
		name    string
		body    string
		wantErr string
	}{
		{"nested without requested number", transportDetailOrganizer, "transport organizer tree did not contain transport request TR-EXAMPLE-MISSING"},
		{"empty organizer", transportDetailRoot + "<tm:workbench/><tm:customizing/></tm:root>", "transport organizer tree did not contain transport request TR-EXAMPLE-MISSING"},
		{"direct with different number", transportDetailRoot + transportDetailRequest + "</tm:root>", "transport detail response for TR-EXAMPLE-MISSING contained request TR-EXAMPLE"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, mock := newTransportTestClient(t, map[string][]string{
				"/sap/bc/adt/cts/transportrequests/TR-EXAMPLE-MISSING": {tc.body},
			})
			got, err := c.GetTransport(context.Background(), "TR-EXAMPLE-MISSING")
			if got != nil || err == nil || err.Error() != tc.wantErr {
				t.Fatalf("GetTransport = (%+v, %v), want (nil, %q)", got, err, tc.wantErr)
			}
			if len(mock.requests) != 1 {
				t.Errorf("GetTransport issued %d requests, want 1", len(mock.requests))
			}
		})
	}
}

func TestTransportTreeFollowsParentFromTaskDetail(t *testing.T) {
	const requestPath = "/sap/bc/adt/cts/transportrequests/TR-EXAMPLE"
	const taskPath = requestPath + "-TASK"
	detail := transportDetailRoot + transportDetailRequest + "</tm:root>"
	c, mock := newTransportTestClient(t, map[string][]string{
		taskPath:    {detail},
		requestPath: {detail},
	})

	got, err := c.transportTree(t.Context(), "TR-EXAMPLE-TASK")
	if err != nil {
		t.Fatal(err)
	}
	if got.Number != "TR-EXAMPLE" || len(got.Tasks) != 1 || got.Tasks[0].Number != "TR-EXAMPLE-TASK" {
		t.Fatalf("transportTree = %+v, want parent and its task", got)
	}
	if len(mock.requests) != 2 {
		t.Errorf("transportTree issued %d requests, want task then parent", len(mock.requests))
	}
}
