package adt

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

// The answer's shape is a system's own (SAP_BASIS 816), names changed.
const sourceSearchXML = `<?xml version="1.0" encoding="utf-8"?>
<textsearch:textSearchResult numberOfResults="2" totalNumberOfResults="-1" queryTimeMillis="0" xmlns:textsearch="http://www.sap.com/adt/ris/textsearch">
<textsearch:textSearchObjects>
<textsearch:textSearchObject uri="/sap/bc/adt/repository/proxyurimappings?id=sris.objectType&amp;content=objectType%3aCLASI%2cobjectName%3aZCL_DEMO%3d%3d%3d%3dCCAU" parentUri="/sap/bc/adt/repository/proxyurimappings?id=sris.objectType&amp;content=objectType%3aCLASOC%2cobjectName%3aZCL_DEMO" isResult="false">
<textsearch:adtMainObject adtcore:name="Test Classes" adtcore:type="CLAS/I" adtcore:description="Include" xmlns:adtcore="http://www.sap.com/adt/core"/>
<textsearch:textLines><textsearch:textLine uri="/sap/bc/adt/repository/proxyurimappings?id=sedi.include&amp;content=ZCL_DEMO%3d%3d%3d%3dCCAU%23start%3d51%2c0%3bend%3d51%2c0">
<textsearch:content>... &lt;b&gt;lv_flag&lt;/b&gt; = lv_ok ).
...</textsearch:content></textsearch:textLine></textsearch:textLines>
</textsearch:textSearchObject>
<textsearch:textSearchObject uri="/sap/bc/adt/repository/proxyurimappings?id=sris.objectType&amp;content=objectType%3aXSLTVT%2cobjectName%3aZDEMO_XSLT" isResult="true">
<textsearch:adtMainObject adtcore:name="ZDEMO_XSLT" adtcore:type="XSLT/VT" xmlns:adtcore="http://www.sap.com/adt/core"/>
<textsearch:textLines><textsearch:textLine uri="/sap/bc/adt/repository/proxyurimappings?id=sris.objectType&amp;content=objectType%3aXSLTVT%2cobjectName%3aZDEMO_XSLT%2cposition%3a25">
<textsearch:content>... &lt;b&gt;LV_FLAG&lt;/b&gt; ...</textsearch:content></textsearch:textLine></textsearch:textLines>
</textsearch:textSearchObject>
<textsearch:textSearchObject uri="/sap/bc/adt/repository/proxyurimappings?id=sris.objectType&amp;content=objectType%3aDEVCK%2cobjectName%3a%24TMP" isResult="false">
<textsearch:adtMainObject adtcore:name="$TMP" adtcore:type="DEVC/K" xmlns:adtcore="http://www.sap.com/adt/core"/>
</textsearch:textSearchObject>
</textsearch:textSearchObjects></textsearch:textSearchResult>`

func TestSearchSource(t *testing.T) {
	var asked url.Values
	client := newStubbedClient(t, &adtRecorder{}, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/sap/bc/adt/repository/informationsystem/textsearch" {
			asked = r.URL.Query()
			_, _ = io.WriteString(w, sourceSearchXML)
		}
	})
	hits, err := client.SearchSource(context.Background(), "lv_flag", "clas", "$tmp", 20)
	if err != nil {
		t.Fatal(err)
	}
	want := []SourceSearchHit{
		{Type: "CLAS/I", Name: "ZCL_DEMO", Include: "ZCL_DEMO====CCAU", Matches: []SourceSearchLine{{Line: 51, Text: "... lv_flag = lv_ok ). ..."}}},
		{Type: "XSLT/VT", Name: "ZDEMO_XSLT", Matches: []SourceSearchLine{{Line: 25, Text: "... LV_FLAG ..."}}},
	}
	if !reflect.DeepEqual(hits, want) {
		t.Errorf("got  %+v\nwant %+v", hits, want)
	}
	for key, value := range map[string]string{"searchString": "lv_flag", "searchFromIndex": "1", "searchToIndex": "20", "objectType": "CLAS", "packageName": "$TMP"} {
		if asked.Get(key) != value {
			t.Errorf("%s = %q, want %q", key, asked.Get(key), value)
		}
	}
}

// An answer of another shape is an error, not "nothing found".
func TestSearchSourceRejectsAnotherDocument(t *testing.T) {
	if _, err := parseSourceSearch([]byte("<html><body>logon</body></html>")); err == nil {
		t.Error("an HTML page passed for an empty result")
	}
}

func TestSourceSearchType(t *testing.T) {
	for given, want := range map[string]string{"clas": "CLAS", "CLAS/OC": "CLAS", "FUGR/F": "FUGR", "FUGR/FF": "FUNC"} {
		if got := sourceSearchType(given); got != want {
			t.Errorf("sourceSearchType(%q) = %q, want %q", given, got, want)
		}
	}
}

func TestSourceSearchIncludeOfAClassWithALongName(t *testing.T) {
	const class = "ZCL_DEMO_NAME_OF_30_CHARACTERS"
	hits, err := parseSourceSearch([]byte(strings.ReplaceAll(sourceSearchXML, "ZCL_DEMO%3d%3d%3d%3dCCAU", class+"CCAU")))
	if err != nil || len(hits) != 2 || hits[0].Name != class || hits[0].Include != class+"CCAU" {
		t.Errorf("hits = %+v, %v", hits, err)
	}
}
