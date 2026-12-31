package adt

import (
	"context"
	"encoding/xml"
	"strings"
	"testing"
)

// injectedName closes the name attribute and adds a second objectReference.
// Unescaped, it makes a well-formed body that activates ZDEMO_PROD as well.
const injectedName = `ZDEMO_OK"/><adtcore:objectReference adtcore:uri="/sap/bc/adt/programs/programs/zdemo_prod" adtcore:name="ZDEMO_PROD`

// objectRefs parses an objectReferences body and returns its references.
func objectRefs(t *testing.T, body string) []struct{ URI, Name string } {
	t.Helper()
	var doc struct {
		Refs []struct {
			URI  string `xml:"uri,attr"`
			Name string `xml:"name,attr"`
		} `xml:"objectReference"`
	}
	if err := xml.Unmarshal([]byte(body), &doc); err != nil {
		t.Fatalf("body is not well-formed XML: %v\n%s", err, body)
	}
	out := make([]struct{ URI, Name string }, 0, len(doc.Refs))
	for _, r := range doc.Refs {
		out = append(out, struct{ URI, Name string }{r.URI, r.Name})
	}
	return out
}

func TestActivate_InjectedNameIsOneObjectReference(t *testing.T) {
	m := &activateHTTP{activate: []string{""}, inactive: func() (int, string) { return 200, "" }}
	const objURL = `/sap/bc/adt/programs/programs/zdemo_ok" adtcore:name="X`
	_, _ = m.client("TESTUSER").Activate(context.Background(), objURL, injectedName)
	posts := m.posts()
	if len(posts) == 0 {
		t.Fatal("no activation POST was sent")
	}
	refs := objectRefs(t, posts[0].body)
	if len(refs) != 1 {
		t.Fatalf("objectReferences = %d, want exactly 1:\n%s", len(refs), posts[0].body)
	}
	if refs[0].Name != injectedName || refs[0].URI != objURL {
		t.Errorf("reference = %+v, want the caller's values verbatim as data", refs[0])
	}
}

func TestActivateMultiple_InjectedNameStaysInItsReference(t *testing.T) {
	m := &activateHTTP{activate: []string{""}, inactive: func() (int, string) { return 200, "" }}
	_, _ = m.client("TESTUSER").ActivateMultiple(context.Background(), []ObjectRef{
		{URI: "/sap/bc/adt/programs/programs/zdemo_a", Name: injectedName},
		{URI: "/sap/bc/adt/programs/programs/zdemo_b", Name: "ZDEMO_B"},
	})
	posts := m.posts()
	if len(posts) == 0 {
		t.Fatal("no activation POST was sent")
	}
	if refs := objectRefs(t, posts[0].body); len(refs) != 2 {
		t.Fatalf("objectReferences = %d, want 2:\n%s", len(refs), posts[0].body)
	}
}

// Every create body takes Name, PackageName, ParentName and Description from
// the caller; none of them may add an element or an attribute.
func TestCreateBodies_EscapeCallerValues(t *testing.T) {
	const evil = `X"/><adtcore:packageRef adtcore:name="ZDEMO_FOREIGN`
	types := []CreatableObjectType{
		ObjectTypeProgram, ObjectTypeClass, ObjectTypePackage, ObjectTypeFunctionMod,
		ObjectTypeSRVD, ObjectTypeSRVB, ObjectTypeBDEF, ObjectTypeDDLX, ObjectTypeDCLS,
	}
	for _, typ := range types {
		ti, ok := objectTypes[typ]
		if !ok {
			t.Fatalf("no type info for %s", typ)
		}
		body := buildCreateObjectBody(CreateObjectOptions{
			ObjectType:        typ,
			Name:              evil,
			PackageName:       evil,
			ParentName:        evil,
			Description:       evil,
			ServiceDefinition: evil,
			Responsible:       evil,
		}, ti, "TESTUSER")
		if strings.Contains(body, `"/><adtcore:packageRef adtcore:name="ZDEMO_FOREIGN`) {
			t.Errorf("%s: caller value reached the body unescaped:\n%s", typ, body)
		}
		if err := xml.Unmarshal([]byte(body), new(struct{})); err != nil {
			t.Errorf("%s: body is not well-formed: %v\n%s", typ, err, body)
		}
	}
}
