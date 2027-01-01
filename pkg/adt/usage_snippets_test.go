package adt

import (
	"context"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

// Both answers follow the samples of abap-adt-api (src/api/syntax.test.ts).
const snippetReferencesXML = `<?xml version="1.0" encoding="utf-8"?>
<usageReferences:usageReferenceResult xmlns:usageReferences="http://www.sap.com/adt/ris/usageReferences" xmlns:adtcore="http://www.sap.com/adt/core">
  <usageReferences:referencedObjects>
    <usageReferences:referencedObject uri="/sap/bc/adt/programs/programs/zfoo/source/main#start=3,4" isResult="true">
      <usageReferences:adtObject adtcore:name="ZFOO" adtcore:type="PROG/P"/>
      <objectIdentifier>ABC&amp;D</objectIdentifier>
    </usageReferences:referencedObject>
  </usageReferences:referencedObjects>
</usageReferences:usageReferenceResult>`

const usageSnippetsXML = `<?xml version="1.0" encoding="utf-8"?>
<usageReferences:usageSnippetResult xmlns:usageReferences="http://www.sap.com/adt/ris/usageReferences">
  <usageReferences:codeSnippetObjects>
    <usageReferences:codeSnippetObject>
      <objectIdentifier>ABC&amp;D</objectIdentifier>
      <usageReferences:codeSnippets>
        <usageReferences:codeSnippet uri="/sap/bc/adt/programs/programs/zfoo/source/main#start=3,4" matches="4-7">
          <content>WRITE foo.</content>
          <description>desc</description>
        </usageReferences:codeSnippet>
      </usageReferences:codeSnippets>
    </usageReferences:codeSnippetObject>
  </usageReferences:codeSnippetObjects>
</usageReferences:usageSnippetResult>`

func TestAddUsageSnippets(t *testing.T) {
	var sent string
	client := newStubbedClient(t, &adtRecorder{}, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/informationsystem/usageReferences"):
			_, _ = io.WriteString(w, snippetReferencesXML)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/informationsystem/usageSnippets"):
			b, _ := io.ReadAll(r.Body)
			sent = string(b)
			_, _ = io.WriteString(w, usageSnippetsXML)
		}
	})
	ctx := context.Background()

	refs, err := client.FindReferences(ctx, "/sap/bc/adt/oo/classes/zcl_demo", 0, 0)
	if err != nil || len(refs) != 1 || refs[0].ObjectIdentifier != "ABC&D" {
		t.Fatalf("references = %+v, %v", refs, err)
	}
	refs = append(refs, UsageReference{Name: "ZDEMO_NO_ID"})
	if err := client.AddUsageSnippets(ctx, refs); err != nil {
		t.Fatal(err)
	}
	if strings.Count(sent, "<usagereferences:objectIdentifier ") != 1 ||
		!strings.Contains(sent, `<usagereferences:objectIdentifier optional="false">ABC&amp;D</usagereferences:objectIdentifier>`) {
		t.Errorf("request body = %s", sent)
	}
	want := []UsageSnippet{{
		URI: "/sap/bc/adt/programs/programs/zfoo/source/main#start=3,4", Matches: "4-7", Content: "WRITE foo.", Description: "desc",
	}}
	if !reflect.DeepEqual(refs[0].Snippets, want) || refs[1].Snippets != nil {
		t.Errorf("snippets = %+v, %+v", refs[0].Snippets, refs[1].Snippets)
	}
}

func TestAddUsageSnippetsRefusedBySafety(t *testing.T) {
	rec := &adtRecorder{}
	client := newStubbedClient(t, rec, func(http.ResponseWriter, *http.Request) {},
		WithSafety(SafetyConfig{DisallowedOps: "R"}))
	err := client.AddUsageSnippets(context.Background(), []UsageReference{{ObjectIdentifier: "ABC"}})
	if err == nil || len(rec.snapshot()) != 0 {
		t.Errorf("err = %v, requests = %v", err, rec.snapshot())
	}
}
