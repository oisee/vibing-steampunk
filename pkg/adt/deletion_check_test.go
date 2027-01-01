package adt

import (
	"context"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

// The shape follows a check recorded for an object with a knowledge transfer document.
const deletionCheckXML = `<?xml version="1.0" encoding="utf-8"?><del:checkResponse xmlns:del="http://www.sap.com/adt/deletion">` +
	`<del:object del:externalStrongReferences="0" del:externalWeakReferences="1" del:isDeletable="true" adtcore:uri="/sap/bc/adt/oo/classes/zcl_demo" adtcore:type="CLAS/OC" adtcore:name="ZCL_DEMO" adtcore:packageName="ZDEMO" xmlns:adtcore="http://www.sap.com/adt/core">` +
	`<del:lockUser>TESTUSER</del:lockUser>` +
	`<del:lockingTransport><del:recording>false</del:recording><del:result/><del:lockingTransport><del:trkorr>TR-EXAMPLE</del:trkorr><del:owner/><del:description/></del:lockingTransport><del:transportLayer/></del:lockingTransport>` +
	`<del:message del:priority="0" del:type="S"><del:text/></del:message>` +
	`<del:message del:priority="0" del:type="W"><del:text>Used by 1 other object.</del:text></del:message>` +
	`<del:includedObject del:canBeDeletedWithoutParent="true" del:mustBeDeletedWithParent="true" del:isDeletable="true" adtcore:uri="/sap/bc/adt/documentation/ktd/documents/zcl_demo" adtcore:type="SKTD/TYP" adtcore:name="ZCL_DEMO"/>` +
	`</del:object></del:checkResponse>`

func TestCheckDeletion(t *testing.T) {
	var sent string
	answer := deletionCheckXML
	client := newStubbedClient(t, &adtRecorder{}, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/sap/bc/adt/deletion/check" {
			body, _ := io.ReadAll(r.Body)
			sent = string(body)
			_, _ = io.WriteString(w, answer)
		}
	}, WithReadOnly())

	got, err := client.CheckDeletion(context.Background(), "/sap/bc/adt/oo/classes/zcl_demo")
	if err != nil {
		t.Fatal(err)
	}
	want := &DeletionCheck{
		Type: "CLAS/OC", Name: "ZCL_DEMO", Package: "ZDEMO", Deletable: true, WeakReferences: 1,
		LockedBy: "TESTUSER", Transport: "TR-EXAMPLE",
		Messages: []DeletionMessage{{Type: "W", Text: "Used by 1 other object."}},
		Included: []DeletionCheck{{Type: "SKTD/TYP", Name: "ZCL_DEMO", Deletable: true}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
	if !strings.Contains(sent, `<del:object adtcore:uri="/sap/bc/adt/oo/classes/zcl_demo"/>`) {
		t.Errorf("request = %s", sent)
	}

	answer = `<del:checkResponse xmlns:del="http://www.sap.com/adt/deletion"/>`
	if _, err := client.CheckDeletion(context.Background(), "/sap/bc/adt/oo/classes/zcl_demo"); err == nil {
		t.Error("an answer without the object must not pass for a check")
	}
}
