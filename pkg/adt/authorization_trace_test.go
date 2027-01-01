package adt

import (
	"context"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestAuthorizationTrace(t *testing.T) {
	var statements []string
	client := newStubbedClient(t, &adtRecorder{}, func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, "datapreview/freestyle") {
			return
		}
		b, _ := io.ReadAll(r.Body)
		statement := strings.Join(strings.Fields(string(b)), " ")
		statements = append(statements, statement)
		if strings.Contains(statement, "FROM tobj") {
			_, _ = io.WriteString(w, previewXML([]string{"OBJCT", "FIEL1", "FIEL2"}, []string{"S_DEVELOP", "DEVCLASS", "OBJTYPE"}))
			return
		}
		_, _ = io.WriteString(w, previewXML(
			[]string{"USERNAME", "NAME", "TYPE", "OBJECT", "RC", "FIELD1", "FIELD2", "FIELD3", "ABAPPROG", "ABAPLINE", "FIRSTCALL"},
			[]string{"TESTUSER", "SE38", "TR", "S_DEVELOP", "4", "ZDEMO", "PROG", "X", "ZDEMO_REPORT", "12", "20260102030405 "},
			[]string{"TESTUSER", "", "RF", "Z_UNKNOWN", "0", "01", "", "", "", "", ""},
		))
	})

	got, err := client.AuthorizationTrace(context.Background(), AuthorizationTraceFilter{User: "testuser", Object: "O'X", OnlyFailures: true})
	want := []AuthorizationCheck{
		{User: "TESTUSER", Application: "SE38", Object: "S_DEVELOP", ReturnCode: 4, Program: "ZDEMO_REPORT", Line: 12,
			Fields: map[string]string{"DEVCLASS": "ZDEMO", "OBJTYPE": "PROG", "FIELD3": "X"}, FirstCall: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)},
		{User: "TESTUSER", Application: "RF", Object: "Z_UNKNOWN", Passed: true, Fields: map[string]string{"FIELD1": "01"}},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("checks = %+v, %v", got, err)
	}
	if len(statements) != 2 {
		t.Fatalf("statements = %q", statements)
	}
	if !strings.Contains(statements[0], "WHERE username = 'TESTUSER' AND object = 'O''X' AND rc <> '0' ORDER BY firstcall DESCENDING") {
		t.Errorf("trace query = %s", statements[0])
	}
	if !strings.Contains(statements[1], "IN ( 'S_DEVELOP', 'Z_UNKNOWN' )") {
		t.Errorf("field query = %s", statements[1])
	}
}
