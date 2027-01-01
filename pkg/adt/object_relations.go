package adt

import (
	"context"
	"encoding/xml"
	"fmt"
	"net/http"
	"strings"
)

// ObjectRelations is the relationship network of one repository object, as the
// Relation Explorer of ADT shows it.
type ObjectRelations struct {
	Context   string                  `json:"context" xml:"activeContext"`
	Contexts  []ObjectRelationContext `json:"contexts,omitempty" xml:"context"`
	Objects   []RelatedObject         `json:"objects" xml:"objectReference"`
	Relations []ObjectRelation        `json:"relations" xml:"relation"`
}

// ObjectRelationContext is a kind of relation SAP offers for the object.
type ObjectRelationContext struct {
	ID   string `json:"id" xml:"id,attr"`
	Name string `json:"name" xml:"displayName,attr"`
}

// RelatedObject is one node of the network; the object asked about is among them.
type RelatedObject struct {
	Name        string `json:"name" xml:"name,attr"`
	Type        string `json:"type" xml:"type,attr"`
	URI         string `json:"uri" xml:"uri,attr"`
	Package     string `json:"package,omitempty" xml:"packageName,attr"`
	Description string `json:"description,omitempty" xml:"description,attr"`
}

// ObjectRelation joins two objects by URI, in SAP's parent to child order: in
// the context WUL the child is the object that uses the parent.
type ObjectRelation struct {
	Parent string `json:"parent" xml:"object1"`
	Child  string `json:"child" xml:"object2"`
}

// GetObjectRelations reads the relations of an object in one context: ENV for
// the objects it uses, WUL for those using it, or another id SAP lists for it.
func (c *Client) GetObjectRelations(ctx context.Context, objectURI, relationContext string) (*ObjectRelations, error) {
	if err := c.checkSafety(OpRead, "GetObjectRelations"); err != nil {
		return nil, err
	}
	if objectURI == "" || relationContext == "" {
		return nil, fmt.Errorf("object URI and context are required")
	}
	resp, err := c.transport.Request(ctx, "/sap/bc/adt/objectrelations/network", &RequestOptions{
		Method: http.MethodPost,
		Body: []byte(`<or:request xmlns:or="http://www.sap.com/adt/objectrelations" xmlns:adtcore="http://www.sap.com/adt/core">` +
			`<or:reference adtcore:uri="` + escapeXML(objectURI) + `"/>` +
			`<or:preferredContext>` + escapeXML(relationContext) + `</or:preferredContext></or:request>`),
		ContentType: "application/vnd.sap.adt.objectrelations.request.v1+xml",
		Accept:      "*/*",
	})
	if err != nil {
		return nil, fmt.Errorf("reading the relations of %s: %w", objectURI, err)
	}
	network := ObjectRelations{Objects: []RelatedObject{}, Relations: []ObjectRelation{}}
	if err := xml.Unmarshal(resp.Body, &network); err != nil {
		return nil, fmt.Errorf("parsing the relations of %s: %w", objectURI, err)
	}
	// The context is only a preference to SAP; relations of another kind would be misread.
	if network.Context != relationContext {
		ids := make([]string, 0, len(network.Contexts))
		for _, offered := range network.Contexts {
			ids = append(ids, offered.ID)
		}
		return nil, fmt.Errorf("SAP answered with context %q instead of %q for %s; it offers: %s",
			network.Context, relationContext, objectURI, strings.Join(ids, ", "))
	}
	return &network, nil
}
