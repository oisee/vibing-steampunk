package adt

import (
	"context"
	"io"
	"net/http"
	"reflect"
	"testing"
)

const testLockObjectXML = `<?xml version="1.0" encoding="utf-8"?><enqu:lockobject adtcore:responsible="SAP" adtcore:masterLanguage="EN" adtcore:masterSystem="SAP" adtcore:abapLanguageVersion="standard" adtcore:name="EMEKKOE" adtcore:type="ENQU/DL" adtcore:changedAt="2025-11-25T21:28:09Z" adtcore:version="active" adtcore:changedBy="SAP" adtcore:createdBy="SAP" adtcore:description="Purchasing Document Exclusive" adtcore:language="EN" xmlns:enqu="http://www.sap.com/adt/ddic/enqu" xmlns:adtcore="http://www.sap.com/adt/core"><adtcore:packageRef adtcore:uri="/sap/bc/adt/packages/me" adtcore:type="DEVC/K" adtcore:name="ME" adtcore:description="Purchasing"/><enqu:content><enqu:allowRFC>false</enqu:allowRFC><enqu:primaryTable><enqu:tableName>EKKO</enqu:tableName><enqu:lockMode>E</enqu:lockMode></enqu:primaryTable><enqu:secondaryTables><enqu:secondaryTable><enqu:tableName>EKPO</enqu:tableName><enqu:lockMode>E</enqu:lockMode></enqu:secondaryTable></enqu:secondaryTables><enqu:lockParameters><enqu:lockParameter><enqu:parameterWanted>true</enqu:parameterWanted><enqu:parameterName>MANDT</enqu:parameterName><enqu:tableName>EKKO</enqu:tableName><enqu:fieldName>MANDT</enqu:fieldName></enqu:lockParameter><enqu:lockParameter><enqu:parameterWanted>true</enqu:parameterWanted><enqu:parameterName>EBELN</enqu:parameterName><enqu:tableName>EKKO</enqu:tableName><enqu:fieldName>EBELN</enqu:fieldName></enqu:lockParameter><enqu:lockParameter><enqu:parameterWanted>false</enqu:parameterWanted><enqu:parameterName>EBELN</enqu:parameterName><enqu:tableName>EKPO</enqu:tableName><enqu:fieldName>EBELN</enqu:fieldName></enqu:lockParameter><enqu:lockParameter><enqu:parameterWanted>true</enqu:parameterWanted><enqu:parameterName>EBELP</enqu:parameterName><enqu:tableName>EKPO</enqu:tableName><enqu:fieldName>EBELP</enqu:fieldName></enqu:lockParameter></enqu:lockParameters><enqu:lockModules><enqu:lockModule adtcore:uri="/sap/bc/adt/functions/groups/%2f1bcdwben%2fmen0000/fmodules/enqueue_emekkoe" adtcore:type="FUGR/FF" adtcore:name="ENQUEUE_EMEKKOE"/><enqu:lockModule adtcore:uri="/sap/bc/adt/functions/groups/%2f1bcdwben%2fmen0000/fmodules/dequeue_emekkoe" adtcore:type="FUGR/FF" adtcore:name="DEQUEUE_EMEKKOE"/></enqu:lockModules></enqu:content></enqu:lockobject>`

const testTableSettingsXML = `<?xml version="1.0" encoding="utf-8"?><ts:tableSettings adtcore:name="ZTEST" adtcore:type="TABL/DTT" adtcore:changedAt="2026-10-12T05:03:20Z" adtcore:version="inactive" adtcore:createdAt="2026-10-12T00:00:00Z" adtcore:changedBy="TESTUSER" adtcore:createdBy="TESTUSER" adtcore:description="Demo" adtcore:descriptionTextLimit="-1" adtcore:language="EN" xmlns:ts="http://www.sap.com/dictionary/table/settings" xmlns:adtcore="http://www.sap.com/adt/core"><adtcore:containerRef adtcore:uri="/sap/bc/adt/ddic/tables/ztest" adtcore:type="TABL/DT" adtcore:name="ZTEST"/><ts:dataClassCategory>APPL0</ts:dataClassCategory><ts:sizeCategory>0</ts:sizeCategory><ts:buffering><ts:allowed>X</ts:allowed><ts:type>G</ts:type><ts:areaKeyFields>1</ts:areaKeyFields></ts:buffering><ts:storageType/><ts:sharingType/><ts:loadUnit/><ts:translation ts:value="" ts:isVisible="false" ts:isEditable="false" ts:granularity="2"/><ts:loggingEnabled>false</ts:loggingEnabled><ts:supportsLoggingAssessment>false</ts:supportsLoggingAssessment></ts:tableSettings>`

func TestGetLockObject(t *testing.T) {
	c := newStubbedClient(t, &adtRecorder{}, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/sap/bc/adt/ddic/lockobjects/sources/EMEKKOE" {
			_, _ = io.WriteString(w, testLockObjectXML)
		}
	})
	got, err := c.GetLockObject(context.Background(), "emekkoe")
	if err != nil {
		t.Fatal(err)
	}
	want := &LockObject{
		Name: "EMEKKOE", Description: "Purchasing Document Exclusive", Package: "ME", Version: "active",
		PrimaryTable:    LockTable{"EKKO", "E"},
		SecondaryTables: []LockTable{{"EKPO", "E"}},
		LockParameters: []LockParameter{
			{"MANDT", "EKKO", "MANDT", true}, {"EBELN", "EKKO", "EBELN", true},
			{"EBELN", "EKPO", "EBELN", false}, {"EBELP", "EKPO", "EBELP", true},
		},
		LockModules: []string{"ENQUEUE_EMEKKOE", "DEQUEUE_EMEKKOE"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
}

func TestGetTableSettings(t *testing.T) {
	c := newStubbedClient(t, &adtRecorder{}, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/sap/bc/adt/ddic/db/settings/ztest" {
			_, _ = io.WriteString(w, testTableSettingsXML)
		}
	})
	got, err := c.GetTableSettings(context.Background(), "ZTEST")
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "ZTEST" || got.Version != "inactive" || got.DataClass != "APPL0" || got.LoggingOn ||
		got.Buffering != (TableBuffering{Allowed: "X", Type: "G", AreaKeyFields: 1}) {
		t.Errorf("got %+v", got)
	}
}
