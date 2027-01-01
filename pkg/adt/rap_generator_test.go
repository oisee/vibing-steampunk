package adt

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

const (
	rapGenProposal = `{"metadata":{},"general":{"referenceObjectName":"ZTRAVEL","description":"ZTRAVEL"},"businessService":{"serviceDefinition":{"name":"ZUI_ZTRAVEL_O4"},"serviceBinding":{"name":"ZUI_ZTRAVEL_O4","bindingType":"OData V4 - UI"}}}`
	rapGenInput    = `{"metadata":{"package":"$TMP","masterLanguage":"EN"},"general":{"referenceObjectName":"ZTRAVEL","description":"Travel"},"businessService":{"serviceDefinition":{"name":"ZUI_ZTRAVEL_O4"},"serviceBinding":{"name":"ZUI_ZTRAVEL_O4","bindingType":"OData V4 - UI"}}}`
	rapGenOK       = `<?xml version="1.0" encoding="utf-8"?><asx:abap version="1.0" xmlns:asx="http://www.sap.com/abapxml"><asx:values><DATA><SEVERITY>OK</SEVERITY><SHORT_TEXT/><LONG_TEXT/></DATA></asx:values></asx:abap>`
	rapGenError    = `<?xml version="1.0" encoding="utf-8"?><asx:abap version="1.0" xmlns:asx="http://www.sap.com/abapxml"><asx:values><DATA><SEVERITY>ERROR</SEVERITY><SHORT_TEXT>I_LANGUAGE of type DDLS already exists.</SHORT_TEXT><LONG_TEXT/></DATA></asx:values></asx:abap>`
	rapGenObjects  = `<?xml version="1.0" encoding="utf-8"?><adtcore:objectReferences xmlns:adtcore="http://www.sap.com/adt/core"><adtcore:objectReference adtcore:uri="/sap/bc/adt/businessservices/bindings/zui_ztravel_o4" adtcore:type="SRVB/SVB" adtcore:name="ZUI_ZTRAVEL_O4" adtcore:description="CREATE"/></adtcore:objectReferences>`
)

func rapGenStub(t *testing.T, rec *adtRecorder, validation string, opts ...Option) *Client {
	return newStubbedClient(t, rec, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			if body, _ := io.ReadAll(r.Body); string(body) != rapGenInput {
				t.Errorf("%s body = %s", r.URL.Path, body)
			}
		}
		switch strings.TrimPrefix(r.URL.Path, "/sap/bc/adt/businessservices/generators/uiservice") {
		case "/content":
			_, _ = io.WriteString(w, rapGenProposal)
		case "/validation":
			_, _ = io.WriteString(w, validation)
		case "/preview", "":
			_, _ = io.WriteString(w, rapGenObjects)
		}
	}, opts...)
}

func rapGenRuns(rec *adtRecorder) (runs []wireCall) {
	for _, call := range rec.snapshot() {
		if call.method == http.MethodPost && strings.HasSuffix(call.path, "/uiservice") {
			runs = append(runs, call)
		}
	}
	return runs
}

func TestGenerateRAPService(t *testing.T) {
	opts := RAPGeneratorOptions{Table: "ztravel", Package: "$tmp",
		Content: map[string]any{"general": map[string]any{"description": "Travel"}}}

	rec := &adtRecorder{}
	result, err := rapGenStub(t, rec, rapGenOK).GenerateRAPService(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Planned) != 1 || len(result.Confirmed) != 1 || result.Confirmed[0].Name != "ZUI_ZTRAVEL_O4" {
		t.Errorf("result = %+v", result)
	}
	runs := rapGenRuns(rec)
	if len(runs) != 1 || runs[0].query.Get("referencedObject") != "/sap/bc/adt/ddic/tables/ztravel" || !runs[0].query.Has("corrNr") {
		t.Errorf("runs = %+v", runs)
	}

	rec = &adtRecorder{}
	_, err = rapGenStub(t, rec, rapGenError).GenerateRAPService(context.Background(), opts)
	if err == nil || !strings.Contains(err.Error(), "already exists") || len(rapGenRuns(rec)) != 0 {
		t.Errorf("failed validation: err = %v, runs = %v", err, rapGenRuns(rec))
	}
}

func TestGenerateRAPService_RefusedBeforeAnyRequest(t *testing.T) {
	for name, tc := range map[string]struct {
		opts   RAPGeneratorOptions
		option Option
		want   string
	}{
		"read-only":       {RAPGeneratorOptions{Table: "ZTRAVEL", Package: "$TMP"}, WithReadOnly(), "blocked"},
		"foreign package": {RAPGeneratorOptions{Table: "ZTRAVEL", Package: "ZDEMO_PKG"}, WithAllowedPackages("$TMP"), "ZDEMO_PKG"},
		"transport off":   {RAPGeneratorOptions{Table: "ZTRAVEL", Package: "ZDEMO_PKG", Transport: "TR-EXAMPLE"}, WithAllowedPackages("ZDEMO_PKG"), "transportable"},
		"no transport":    {RAPGeneratorOptions{Table: "ZTRAVEL", Package: "ZDEMO_PKG"}, WithAllowTransportableEdits(), "transport request"},
		"generator":       {RAPGeneratorOptions{Generator: "../x", Table: "ZTRAVEL", Package: "$TMP"}, WithAllowTransportableEdits(), "unknown generator"},
	} {
		t.Run(name, func(t *testing.T) {
			rec := &adtRecorder{}
			_, err := rapGenStub(t, rec, rapGenOK, tc.option).GenerateRAPService(context.Background(), tc.opts)
			if err == nil || !strings.Contains(err.Error(), tc.want) || len(rec.snapshot()) != 0 {
				t.Errorf("err = %v, calls = %v", err, rec.snapshot())
			}
		})
	}
}

func TestRAPGeneratorContent_RefusesForeignKeys(t *testing.T) {
	for _, content := range []map[string]any{
		{"metadata": map[string]any{"package": "ZOTHER"}},
		{"general": map[string]any{"referenceObjectName": "ZOTHER"}},
		{"general": map[string]any{"unknown": "x"}},
		{"general": "x"},
	} {
		_, err := rapGenStub(t, &adtRecorder{}, rapGenOK).RAPGeneratorContent(context.Background(),
			RAPGeneratorOptions{Table: "ZTRAVEL", Package: "$TMP", Content: content})
		if err == nil {
			t.Errorf("content %v was accepted", content)
		}
	}
}
