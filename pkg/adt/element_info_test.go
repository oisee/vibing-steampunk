package adt

import (
	"context"
	"io"
	"net/http"
	"testing"
)

func TestElementFullName(t *testing.T) {
	for _, tc := range [][4]string{
		{"CLAS", "zcl_demo", "", `\TY:ZCL_DEMO`},
		{"CLAS", "zcl_demo", "run", `\TY:ZCL_DEMO\ME:RUN`},
		{"CLAS", "cl_message", "if_message~get_text", `\TY:CL_MESSAGE\IN:IF_MESSAGE\ME:GET_TEXT`},
		{"FUNC", "z_demo", "", `\FU:Z_DEMO`},
		{"DOMA", "xfeld", "", `\DO:XFELD`},
		{"", `\TY:ZCL_DEMO\ME:RUN`, "", `\TY:ZCL_DEMO\ME:RUN`},
	} {
		if got := ElementFullName(tc[0], tc[1], tc[2]); got != tc[3] {
			t.Errorf("ElementFullName(%q) = %s, want %s", tc[:3], got, tc[3])
		}
	}
}

// The answer follows the ones sapcli recorded on SAP_BASIS 816.
const elementInfoFunctionXML = `<?xml version="1.0" encoding="utf-8"?>
<abapsource:elementInfo xmlns:abapsource="http://www.sap.com/adt/abapsource" xmlns:adtcore="http://www.sap.com/adt/core" adtcore:type="FUGR/FF" adtcore:name="RFC_READ_TABLE">
  <abapsource:properties/>
  <atom:link xmlns:atom="http://www.w3.org/2005/Atom" href="/sap/bc/adt/navigation/target?fullname=%5CFU%3ARFC_READ_TABLE" rel="http://www.sap.com/adt/relations/navigation"/>
  <abapsource:elementInfo adtcore:type="FUGR/FFP" adtcore:name="QUERY_TABLE">
    <abapsource:properties>
      <abapsource:entry abapsource:key="paramType">importing</abapsource:entry>
      <abapsource:entry abapsource:key="optional">false</abapsource:entry>
      <abapsource:entry abapsource:key="abapType">TYPE TABNAME</abapsource:entry>
    </abapsource:properties>
    <abapsource:documentation abapsource:rel="shorttext" abapsource:type="text/plain">Table read</abapsource:documentation>
    <abapsource:documentation abapsource:rel="abapdoc" abapsource:type="text/html">&lt;p class=&quot;shorttext synchronized&quot;&gt;Table read&lt;/p&gt; Any &lt;em&gt;transparent&lt;/em&gt; table</abapsource:documentation>
  </abapsource:elementInfo>
</abapsource:elementInfo>`

func TestGetElementInfo(t *testing.T) {
	client := newStubbedClient(t, &adtRecorder{}, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/sap/bc/adt/abapsource/codecompletion/elementinfo" {
			return
		}
		if r.URL.Query().Get("fullname") == `\FU:RFC_READ_TABLE` {
			w.Header().Set("Content-Type", "application/vnd.sap.adt.elementinfo+xml; charset=utf-8")
			_, _ = io.WriteString(w, elementInfoFunctionXML)
		}
	})

	info, err := client.GetElementInfo(context.Background(), `\FU:RFC_READ_TABLE`)
	if err != nil {
		t.Fatal(err)
	}
	if info.Type != "FUGR/FF" || info.Name != "RFC_READ_TABLE" || len(info.Elements) != 1 {
		t.Fatalf("info = %+v", info)
	}
	p := info.Elements[0]
	if p.Name != "QUERY_TABLE" || p.Documentation != "Table read Any transparent table" || p.Properties["abapType"] != "TYPE TABNAME" || p.Properties["paramType"] != "importing" {
		t.Errorf("parameter = %+v", p)
	}
	if _, err := client.GetElementInfo(context.Background(), `\TY:ZNONE`); err == nil {
		t.Error("an empty answer means the element is unknown")
	}
}
