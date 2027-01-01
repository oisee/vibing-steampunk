package adt

import (
	"context"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

const objectRelationsXML = `<?xml version="1.0" encoding="utf-8"?><oro:networkResponse xmlns:oro="http://www.sap.com/adt/objectrelations"><oro:activeContext>WUL</oro:activeContext>` +
	`<oro:context oro:id="ENV" oro:displayName="Used Objects" oro:supportsComponents="false" oro:isDefault="false" oro:relevance="7"/>` +
	`<oro:context oro:id="WUL" oro:displayName="Using Objects" oro:supportsComponents="false" oro:isDefault="false" oro:relevance="6"/>` +
	`<oro:relation oro:relationType="parentChild" oro:state="A"><oro:object1>/sap/bc/adt/bo/behaviordefinitions/zdemo_bo</oro:object1><oro:object2>/sap/bc/adt/oo/classes/zbp_demo_bo</oro:object2></oro:relation>` +
	`<oro:objectReference oro:displayName="Pool" oro:exists="true" oro:version="active" adtcore:uri="/sap/bc/adt/oo/classes/zbp_demo_bo" adtcore:type="CLAS/OC" adtcore:name="ZBP_DEMO_BO" adtcore:packageName="ZDEMO" adtcore:description="Behavior pool" xmlns:adtcore="http://www.sap.com/adt/core"/>` +
	`<oro:objectReference oro:exists="true" oro:version="active" adtcore:uri="/sap/bc/adt/bo/behaviordefinitions/zdemo_bo" adtcore:type="BDEF/BDO" adtcore:name="ZDEMO_BO" xmlns:adtcore="http://www.sap.com/adt/core"/>` +
	`</oro:networkResponse>`

func TestGetObjectRelations(t *testing.T) {
	var method, path, contentType, body string
	client := newStubbedClient(t, &adtRecorder{}, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			raw, _ := io.ReadAll(r.Body)
			method, path, contentType, body = r.Method, r.URL.Path, r.Header.Get("Content-Type"), string(raw)
		}
		_, _ = io.WriteString(w, objectRelationsXML)
	})
	const uri = "/sap/bc/adt/bo/behaviordefinitions/zdemo_bo"

	got, err := client.GetObjectRelations(context.Background(), uri, "WUL")
	if err != nil {
		t.Fatal(err)
	}
	if method != http.MethodPost || path != "/sap/bc/adt/objectrelations/network" ||
		contentType != "application/vnd.sap.adt.objectrelations.request.v1+xml" {
		t.Errorf("request = %s %s (%s)", method, path, contentType)
	}
	if !strings.Contains(body, `<or:reference adtcore:uri="`+uri+`"/><or:preferredContext>WUL</or:preferredContext>`) {
		t.Errorf("body = %s", body)
	}
	want := &ObjectRelations{
		Context:  "WUL",
		Contexts: []ObjectRelationContext{{ID: "ENV", Name: "Used Objects"}, {ID: "WUL", Name: "Using Objects"}},
		Objects: []RelatedObject{
			{Name: "ZBP_DEMO_BO", Type: "CLAS/OC", URI: "/sap/bc/adt/oo/classes/zbp_demo_bo", Package: "ZDEMO", Description: "Behavior pool"},
			{Name: "ZDEMO_BO", Type: "BDEF/BDO", URI: uri},
		},
		Relations: []ObjectRelation{{Parent: uri, Child: "/sap/bc/adt/oo/classes/zbp_demo_bo"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("relations = %+v", got)
	}

	if _, err := client.GetObjectRelations(context.Background(), uri, "BO"); err == nil || !strings.Contains(err.Error(), "it offers: ENV, WUL") {
		t.Errorf("an answer in another context must be an error, got %v", err)
	}
}

func TestGetObjectRelationsRefusedBySafety(t *testing.T) {
	rec := &adtRecorder{}
	client := newStubbedClient(t, rec, func(http.ResponseWriter, *http.Request) {}, WithSafety(SafetyConfig{DisallowedOps: "R"}))
	if _, err := client.GetObjectRelations(context.Background(), "/sap/bc/adt/oo/classes/zcl_demo", "ENV"); err == nil {
		t.Error("expected a refusal")
	}
	if calls := rec.snapshot(); len(calls) != 0 {
		t.Errorf("sent %v", calls)
	}
}
