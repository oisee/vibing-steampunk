package adt

import (
	"context"
	"io"
	"net/http"
	"reflect"
	"testing"
)

func TestRenameSymbol(t *testing.T) {
	const source = "/sap/bc/adt/oo/classes/zcl_demo/source/main"
	c := newInMemoryClient(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-CSRF-Token", "token")
		if r.URL.Path != "/sap/bc/adt/refactorings" {
			return
		}
		q := r.URL.Query()
		if r.Method != http.MethodPost || q.Get("step") != "evaluate" ||
			q.Get("rel") != "http://www.sap.com/adt/relations/refactoring/rename" ||
			q.Get("uri") != source+"#start=22,11;end=22,11" {
			t.Errorf("sent %s %s", r.Method, r.URL)
		}
		_, _ = io.WriteString(w, `<?xml version="1.0" encoding="utf-8"?>
<rename:renameRefactoring xmlns:rename="http://www.sap.com/adt/refactoring/renamerefactoring" xmlns:generic="http://www.sap.com/adt/refactoring/genericrefactoring" xmlns:adtcore="http://www.sap.com/adt/core">
<rename:oldName>get_data</rename:oldName><rename:newName>get_data</rename:newName>
<generic:genericRefactoring><generic:affectedObjects>
<generic:affectedObject adtcore:uri="/sap/bc/adt/oo/classes/zcl_demo/source/main" adtcore:type="CLAS/OC" adtcore:name="ZCL_DEMO"><generic:textReplaceDeltas>
<generic:textReplaceDelta><generic:rangeFragment>#start=5,12;end=5,20</generic:rangeFragment><generic:contentOld>get_data</generic:contentOld></generic:textReplaceDelta>
<generic:textReplaceDelta><generic:rangeFragment>#start=22,9;end=22,17</generic:rangeFragment></generic:textReplaceDelta>
</generic:textReplaceDeltas></generic:affectedObject>
<generic:affectedObject adtcore:uri="/sap/bc/adt/programs/programs/zdemo/source/main" adtcore:type="PROG/P" adtcore:name="ZDEMO"><generic:textReplaceDeltas>
<generic:textReplaceDelta><generic:rangeFragment>#start=8,4;end=8,12</generic:rangeFragment></generic:textReplaceDelta>
</generic:textReplaceDeltas></generic:affectedObject>
</generic:affectedObjects></generic:genericRefactoring></rename:renameRefactoring>`)
	}))

	got, err := c.RenameSymbol(context.Background(), source, 22, 11, "read_data")
	if err != nil {
		t.Fatal(err)
	}
	want := &RenameResult{OldName: "get_data", NewName: "read_data", Edits: []RenameEdit{
		{URI: source, Name: "ZCL_DEMO", Type: "CLAS/OC", Range: "#start=5,12;end=5,20"},
		{URI: source, Name: "ZCL_DEMO", Type: "CLAS/OC", Range: "#start=22,9;end=22,17"},
		{URI: "/sap/bc/adt/programs/programs/zdemo/source/main", Name: "ZDEMO", Type: "PROG/P", Range: "#start=8,4;end=8,12"},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}
