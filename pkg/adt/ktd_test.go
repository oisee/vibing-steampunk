package adt

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"testing"
)

func TestGetKTD(t *testing.T) {
	const field = "/sap/bc/adt/ddic/ddl/sources/zdemo_c_payment/source/main#type=DDLS/DF;name=ValueDate"
	b64 := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	element := func(id, text string) string {
		return `<sktd:element><sktd:id>` + id + `</sktd:id><sktd:text>` + text + `</sktd:text><adtcore:objectReference/>` +
			`<sktd:shortText sktd:text="" sktd:obligation="optional"/></sktd:element>`
	}
	cases := []struct{ name, elements, want string }{
		{"documented parts only", element("ZDEMO_C_PAYMENT", b64("Zahlungen für **heute**\n")) + element("OTHER", "") + element(field, b64("The date")),
			"## ZDEMO_C_PAYMENT\n\nZahlungen für **heute**\n\n## " + field + "\n\nThe date"},
		{"no text", element("ZDEMO_C_PAYMENT", ""), "The document has no text yet."},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := newStubbedClient(t, &adtRecorder{}, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/sap/bc/adt/documentation/ktd/documents/zdemo_c_payment" {
					_, _ = io.WriteString(w, `<sktd:docu xmlns:sktd="http://www.sap.com/wbobj/texts/sktd" xmlns:adtcore="http://www.sap.com/adt/core" adtcore:name="ZDEMO_C_PAYMENT" adtcore:type="SKTD/TYP">`+
						`<adtcore:packageRef adtcore:name="$TMP"/>`+tc.elements+`</sktd:docu>`)
				}
			})
			got, err := c.GetKTD(context.Background(), "ZDEMO_C_PAYMENT")
			if err != nil || got != tc.want {
				t.Errorf("got %q, err %v\nwant %q", got, err, tc.want)
			}
		})
	}
}

func TestGetTransformation(t *testing.T) {
	const source = `<xsl:transform version="1.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform"/>`
	c := newStubbedClient(t, &adtRecorder{}, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.EscapedPath() == "/sap/bc/adt/xslt/transformations/%2FDEMO%2FTO_XML/source/main" {
			_, _ = io.WriteString(w, source)
		}
	})
	got, err := c.GetTransformation(context.Background(), "/DEMO/TO_XML")
	if err != nil || got != source {
		t.Errorf("got %q, err %v", got, err)
	}
}
