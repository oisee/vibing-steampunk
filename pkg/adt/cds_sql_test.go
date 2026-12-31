package adt

import (
	"context"
	"io"
	"net/http"
	"testing"
)

func TestCDSCreateStatements(t *testing.T) {
	c := newInMemoryClient(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-CSRF-Token", "token")
		if r.URL.Path != "/sap/bc/adt/ddic/ddl/createstatements/I_CURRENCY" {
			return
		}
		if r.Method != http.MethodPost || r.Header.Get("Accept") != "application/vnd.sap.adt.ddl.createStatements+xml" {
			t.Errorf("sent %s, Accept %q", r.Method, r.Header.Get("Accept"))
		}
		_, _ = io.WriteString(w, `<?xml version="1.0" encoding="utf-8"?><ddl:source adtcore:name="I_CURRENCY" adtcore:type="DDLS/DF" state="" xmlns:ddl="http://www.sap.com/adt/ddl" xmlns:adtcore="http://www.sap.com/adt/core"><ddl:createStatements><ddl:createStatement adtcore:name="I_CURRENCY" adtcore:type="1" state="A"><ddl:statement>CREATE OR REPLACE VIEW  "IFICURRENCY"  AS SELECT   "TCURC"."MANDT" AS "MANDT" FROM  "TCURC" "TCURC"  </ddl:statement></ddl:createStatement></ddl:createStatements></ddl:source>`)
	}))
	got, err := c.CDSCreateStatements(context.Background(), "i_currency")
	if err != nil {
		t.Fatal(err)
	}
	want := CDSCreateStatement{Name: "I_CURRENCY", SQL: `CREATE OR REPLACE VIEW  "IFICURRENCY"  AS SELECT   "TCURC"."MANDT" AS "MANDT" FROM  "TCURC" "TCURC"`}
	if len(got) != 1 || got[0] != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}
