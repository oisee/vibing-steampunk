package adt

import (
	"context"
	"io"
	"net/http"
	"testing"
)

// The answers follow the ones recorded on S/4HANA; names are neutral.
func TestValidateObjectName(t *testing.T) {
	const exception = `<?xml version="1.0" encoding="utf-8"?><exc:exception xmlns:exc="http://www.sap.com/abapxml/types/communicationframework"><namespace id="com.sap.adt"/>`
	answer := func(content string) string {
		return `<?xml version="1.0" encoding="utf-8"?><asx:abap version="1.0" xmlns:asx="http://www.sap.com/abapxml"><asx:values><DATA>` + content + `</DATA></asx:values></asx:abap>`
	}

	for name, tc := range map[string]struct {
		objectType, url string
		status          int
		body            string
		valid, fails    bool
		message         string
	}{
		"free class": {"CLAS", "/sap/bc/adt/oo/validation/objectname?objname=ZDEMO&objtype=CLAS%2FOC&packagename=%24TMP", 200,
			answer("<CHECK_RESULT>X</CHECK_RESULT>"), true, false, ""},
		"taken class": {"clas", "/sap/bc/adt/oo/validation/objectname?objname=ZDEMO&objtype=CLAS%2FOC&packagename=%24TMP", 400,
			exception + `<type id="InvalidClifName"/><message lang="EN">x</message><localizedMessage lang="EN">Class ZDEMO already exists</localizedMessage></exc:exception>`, false, false, "Class ZDEMO already exists"},
		"free CDS view": {"DDLS", "/sap/bc/adt/ddic/ddl/validation?description=ZDEMO&objname=ZDEMO&packagename=%24TMP", 200,
			answer("<SEVERITY>OK</SEVERITY><SHORT_TEXT/><LONG_TEXT/>"), true, false, ""},
		"taken function group": {"FUGR", "/sap/bc/adt/functions/validation?description=ZDEMO&objname=ZDEMO&objtype=FUGR%2FF&packagename=%24TMP", 200,
			answer("<SEVERITY>ERROR</SEVERITY><SHORT_TEXT>Function group ZDEMO already exists</SHORT_TEXT>"), false, false, "Function group ZDEMO already exists"},
		"another bad request": {"TABL", "/sap/bc/adt/ddic/tables/validation?description=ZDEMO&objname=ZDEMO&packagename=%24TMP", 400,
			exception + `<type id="ExceptionParameterNotFound"/></exc:exception>`, false, true, ""},
		"no verdict": {"DOMA", "/sap/bc/adt/ddic/domains/validation?description=ZDEMO&objname=ZDEMO&packagename=%24TMP", 200,
			answer(""), false, true, ""},
		"unknown verdict": {"DOMA", "/sap/bc/adt/ddic/domains/validation?description=ZDEMO&objname=ZDEMO&packagename=%24TMP", 200,
			answer("<SEVERITY>WARNING</SEVERITY>"), false, true, ""},
	} {
		t.Run(name, func(t *testing.T) {
			var asked string
			client := newStubbedClient(t, &adtRecorder{}, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost {
					return
				}
				query := r.URL.Query()
				query.Del("sap-client")
				query.Del("sap-language")
				asked = r.URL.Path + "?" + query.Encode()
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			})
			got, err := client.ValidateObjectName(context.Background(), tc.objectType, "zdemo", "$tmp")
			if asked != tc.url {
				t.Errorf("asked %s, want %s", asked, tc.url)
			}
			if tc.fails != (err != nil) {
				t.Fatalf("err = %v", err)
			}
			if err == nil && (got.Valid != tc.valid || got.Message != tc.message) {
				t.Errorf("check = %+v", got)
			}
		})
	}
	client := newStubbedClient(t, &adtRecorder{}, func(http.ResponseWriter, *http.Request) { t.Error("nothing to ask SAP") })
	if _, err := client.ValidateObjectName(context.Background(), "PROG", "ZDEMO", "$TMP"); err == nil {
		t.Error("a type without a recorded check must be refused")
	}
}
