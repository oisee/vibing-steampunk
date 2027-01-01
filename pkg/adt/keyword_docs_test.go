package adt

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

// The page frame, the "adtcom:" links and the "Not found" title follow the pages
// recorded on S/4HANA 2025 and ABAP Cloud.
func keywordPage(title, content string) string {
	return `<!DOCTYPE html><html xmlns="http://www.w3.org/1999/xhtml" lang="EN"><head><title>` + title +
		` | ABAP Keyword Documentation</title><style>p { color: red }</style></head><body><div class="topnav"><h1>ABAP Keyword Documentation</h1></div>` +
		`<div id="main"><div id="column-right">` + content + `</div></div></body></html>`
}

func keywordLink(topic, text string) string {
	return `<a href="adtcom:/sap/bc/adt/docu/abap/langu?sap-language=EN&version=X&style=&object=` + topic + `" class="blue" target="_parent">` + text + `</a>`
}

func TestGetKeywordDocs(t *testing.T) {
	var query string
	client := newStubbedClient(t, &adtRecorder{}, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != keywordDocsPath {
			return
		}
		query = r.URL.RawQuery
		switch {
		case r.URL.Query().Get("query") == "SELECT":
			_, _ = io.WriteString(w, keywordPage("Results", `<h2>ABAP Programming Language</h2><span class="tab">`+
				keywordLink("ABAPSELECT", "SELECT, ABAP SQL Statement")+`</span><br/><span class="tab">`+keywordLink("ABAPWITH", "SELECT, WITH")+`</span>`))
		case r.URL.Query().Get("object") == "ABAPSELECT":
			_, _ = io.WriteString(w, keywordPage("SELECT", `<h1>SELECT</h1><div class="syntax"><h2>Syntax</h2><hr/><pre class="syntax"><p><code>SELECT `+
				keywordLink("abapselect_mainquery", "mainquery_clauses")+`&nbsp;<br/>&nbsp;&nbsp;<span>[</span>UNION<span>]</span>.</code></p></pre></div>`+
				`<ul><li>One &amp; two</li></ul>`))
		default:
			title := "Not found"
			if r.URL.Query().Get("query") == "OLDER_RELEASE" {
				title = "Results"
			}
			_, _ = io.WriteString(w, keywordPage(title, `<p>Nothing found.</p>`))
		}
	}, WithLanguage("DE"))
	ctx := context.Background()

	hits, err := client.GetKeywordDocs(ctx, KeywordDocsRequest{Query: "SELECT"})
	if err != nil {
		t.Fatal(err)
	}
	if query != "format=eclipse&language=DE&query=SELECT&sap-client=001&sap-language=DE" {
		t.Errorf("query = %s", query)
	}
	if len(hits.Topics) != 2 || hits.Topics[0] != (KeywordTopic{Name: "ABAPSELECT", Text: "SELECT, ABAP SQL Statement"}) {
		t.Errorf("hits = %+v", hits.Topics)
	}

	topic, err := client.GetKeywordDocs(ctx, KeywordDocsRequest{Topic: "abapselect", Version: "cloud"})
	if err != nil {
		t.Fatal(err)
	}
	if query != "object=ABAPSELECT&sap-client=001&sap-language=DE&style=&version=5" {
		t.Errorf("query = %s", query)
	}
	if topic.Title != "SELECT" || !strings.Contains(topic.Text, "SELECT mainquery_clauses \n  [UNION].") || !strings.Contains(topic.Text, "- One & two") {
		t.Errorf("topic = %q %q", topic.Title, topic.Text)
	}
	if len(topic.Topics) != 1 || topic.Topics[0].Name != "ABAPSELECT_MAINQUERY" {
		t.Errorf("linked topics = %+v", topic.Topics)
	}

	for _, miss := range []KeywordDocsRequest{{Query: "NO_SUCH_KEYWORD_XYZ"}, {Query: "OLDER_RELEASE"}, {Topic: "ABAPNONE"}} {
		if none, err := client.GetKeywordDocs(ctx, miss); err != nil || none != nil {
			t.Errorf("%+v = %+v, %v", miss, none, err)
		}
	}
	if _, err := client.GetKeywordDocs(ctx, KeywordDocsRequest{Topic: "ABAPSELECT", Version: "7.40"}); err == nil {
		t.Error("an unknown version must be refused")
	}
}
