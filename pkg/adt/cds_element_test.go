package adt

import (
	"context"
	"io"
	"net/http"
	"reflect"
	"testing"
)

func TestGetDDICElement(t *testing.T) {
	const ns = ` xmlns:abapsource="http://www.sap.com/adt/abapsource" xmlns:adtcore="http://www.sap.com/adt/core"`
	client := newStubbedClient(t, &adtRecorder{}, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/sap/bc/adt/ddic/ddl/elementinfo" {
			return
		}
		q := r.URL.Query()
		if r.Method != http.MethodGet || r.Header.Get("Accept") != "application/vnd.sap.adt.elementinfo+xml" ||
			q.Get("getTargetForAssociation") != "false" || q.Get("getExtensionViews") != "true" || q.Get("getSecondaryObjects") != "true" {
			t.Errorf("request = %s %s", r.Method, r.URL)
		}
		if q.Get("path") != "spfli" {
			_, _ = io.WriteString(w, `<abapsource:elementInfo`+ns+`><abapsource:properties/></abapsource:elementInfo>`)
			return
		}
		_, _ = io.WriteString(w, `<?xml version="1.0" encoding="utf-8"?>
<abapsource:elementInfo adtcore:uri="/sap/bc/adt/ddic/tables/spfli" adtcore:type="TABL/DT" adtcore:name="spfli"`+ns+`>
  <abapsource:properties/>
  <abapsource:documentation abapsource:rel="shorttext" abapsource:type="text/plain">Flight schedule</abapsource:documentation>
  <abapsource:elementInfo adtcore:type="TABL/DTF" adtcore:name="carrid">
    <abapsource:properties>
      <abapsource:entry abapsource:key="ddicIsKey">true</abapsource:entry>
      <abapsource:entry abapsource:key="ddicDataElement">s_carr_id</abapsource:entry>
      <abapsource:entry abapsource:key="ddicDataType">char</abapsource:entry>
      <abapsource:entry abapsource:key="ddicLength">000003</abapsource:entry>
    </abapsource:properties>
  </abapsource:elementInfo>
</abapsource:elementInfo>`)
	})
	ctx := context.Background()

	got, err := client.GetDDICElement(ctx, "SPFLI")
	want := &DDICElement{
		Type: "TABL/DT", Name: "spfli", URI: "/sap/bc/adt/ddic/tables/spfli", Description: "Flight schedule",
		Elements: []DDICElement{{Type: "TABL/DTF", Name: "carrid", Properties: map[string]string{
			"ddicIsKey": "true", "ddicDataElement": "s_carr_id", "ddicDataType": "char", "ddicLength": "000003",
		}}},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("element = %+v, %v", got, err)
	}
	for _, path := range []string{"ZNONE", " "} {
		if got, err := client.GetDDICElement(ctx, path); err == nil {
			t.Errorf("path %q = %+v, want an error", path, got)
		}
	}
}

func TestGetDDICElementRefusedBySafety(t *testing.T) {
	rec := &adtRecorder{}
	client := newStubbedClient(t, rec, nil)
	client.config.Safety.DisallowedOps = "R"
	if _, err := client.GetDDICElement(context.Background(), "spfli"); err == nil || len(rec.calls) != 0 {
		t.Error("a refused read must fail before any request")
	}
}
