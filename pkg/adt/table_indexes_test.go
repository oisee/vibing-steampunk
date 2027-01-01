package adt

import (
	"context"
	"io"
	"net/http"
	"reflect"
	"testing"
)

func TestGetTableIndexes(t *testing.T) {
	client := newStubbedClient(t, &adtRecorder{}, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sap/bc/adt/ddic/tables/zdemo_tab", "/sap/bc/adt/ddic/tables/zdemo_plain":
		case "/sap/bc/adt/repository/nodestructure":
			nodes := ""
			if r.URL.Query().Get("parent_name") == "ZDEMO_TAB" {
				nodes = `<SEU_ADT_REPOSITORY_OBJ_NODE><OBJECT_TYPE>TABL/DTI</OBJECT_TYPE><OBJECT_NAME>001</OBJECT_NAME><OBJECT_URI>/sap/bc/adt/ddic/db/indexes/zdemo_tab%7e001</OBJECT_URI><DESCRIPTION>Status lookup</DESCRIPTION></SEU_ADT_REPOSITORY_OBJ_NODE>` +
					`<SEU_ADT_REPOSITORY_OBJ_NODE><OBJECT_TYPE>TABL/DTT</OBJECT_TYPE><OBJECT_NAME>ZDEMO_TAB</OBJECT_NAME></SEU_ADT_REPOSITORY_OBJ_NODE>`
			}
			_, _ = io.WriteString(w, `<asx:abap version="1.0" xmlns:asx="http://www.sap.com/abapxml"><asx:values><DATA><TREE_CONTENT>`+nodes+`</TREE_CONTENT></DATA></asx:values></asx:abap>`)
		case "/sap/bc/adt/ddic/db/indexes/zdemo_tab~001/source/main":
			_, _ = io.WriteString(w, `{"formatVersion":"1","header":{"description":"Status lookup","originalLanguage":"en"},"uniqueIndex":true,"bufferIndexOnly":false,"textIndex":false,"indexFields":[{"fieldName":"CLIENT"},{"fieldName":"STATUS"}]}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	ctx := context.Background()

	got, err := client.GetTableIndexes(ctx, "zdemo_tab")
	want := []TableIndex{{ID: "001", Description: "Status lookup", Unique: true, Fields: []string{"CLIENT", "STATUS"}}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("indexes = %+v, %v", got, err)
	}
	if got, err := client.GetTableIndexes(ctx, "ZDEMO_PLAIN"); err != nil || got == nil || len(got) != 0 {
		t.Errorf("a table without an index = %#v, %v", got, err)
	}
	if _, err := client.GetTableIndexes(ctx, "ZNONE"); !IsNotFoundError(err) {
		t.Errorf("a missing table must stay a 404, got %v", err)
	}
}
