package adt

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

var refactoringTransport = regexp.MustCompile(`<(?:\w+:)?transport>\s*([^<\s]+)\s*</`)

// MovePackage assigns an object to another package with ADT's own refactoring, which needs nothing
// installed on the system. objectType is the TADIR type (CLAS, PROG, ...). Without a transport the
// request SAP proposes is used, if it proposes one. It returns the request the move went to.
func (c *Client) MovePackage(ctx context.Context, objectType, name, newPackage, transport string) (string, error) {
	name, newPackage = strings.ToUpper(name), strings.ToUpper(newPackage)
	if err := c.checkMutation(ctx, MutationContext{Op: OpUpdate, OpName: "MovePackage", Package: newPackage, Transport: transport}); err != nil {
		return "", err
	}
	obj, err := c.findForMove(ctx, strings.ToUpper(objectType), name)
	if err != nil {
		return "", err
	}
	if err := c.checkPackageSafety(obj.PackageName); err != nil {
		return "", err
	}

	preview, err := c.postRefactoring(ctx, url.Values{
		"step": {"preview"},
		"rel":  {"http://www.sap.com/adt/relations/refactoring/changepackage"},
	}, `<changepackage:changePackageRefactoring xmlns:changepackage="http://www.sap.com/adt/refactoring/changepackagerefactoring"`+refactoringNS+`>`+
		`<changepackage:oldPackage>`+escapeXML(obj.PackageName)+`</changepackage:oldPackage>`+
		`<changepackage:newPackage>`+escapeXML(newPackage)+`</changepackage:newPackage>`+
		`<generic:genericRefactoring>`+moveBody(obj, newPackage, transport)+`</generic:genericRefactoring>`+
		`<changepackage:userContent/></changepackage:changePackageRefactoring>`)
	if err != nil {
		return "", fmt.Errorf("checking the move of %s to %s: %w", name, newPackage, err)
	}
	if transport == "" {
		if m := refactoringTransport.FindSubmatch(preview); m != nil {
			transport = string(m[1])
			if err := c.checkTransportableEdit(transport, "MovePackage"); err != nil {
				return "", err
			}
		}
	}

	if _, err := c.postRefactoring(ctx, url.Values{"step": {"execute"}},
		`<generic:genericRefactoring`+refactoringNS+`>`+moveBody(obj, newPackage, transport)+`</generic:genericRefactoring>`); err != nil {
		return "", fmt.Errorf("moving %s to %s: %w", name, newPackage, err)
	}
	return transport, nil
}

// findForMove looks the object up in the repository, for its URI, full type and present package.
func (c *Client) findForMove(ctx context.Context, objectType, name string) (*SearchResult, error) {
	results, err := c.SearchObjectByType(ctx, name, objectType, 50)
	if err != nil {
		return nil, fmt.Errorf("looking up %s %s: %w", objectType, name, err)
	}
	for _, r := range results {
		kind, _, _ := strings.Cut(strings.ToUpper(r.Type), "/")
		if !strings.EqualFold(r.Name, name) || kind != objectType {
			continue
		}
		if r.PackageName == "" {
			if r.PackageName, err = c.getObjectPackage(ctx, r.URI, false); err != nil {
				return nil, err
			}
		}
		return &r, nil
	}
	return nil, fmt.Errorf("%s %s not found", objectType, name)
}

const refactoringNS = ` xmlns:generic="http://www.sap.com/adt/refactoring/genericrefactoring" xmlns:adtcore="http://www.sap.com/adt/core"`

func (c *Client) postRefactoring(ctx context.Context, query url.Values, body string) ([]byte, error) {
	resp, err := c.transport.Request(ctx, "/sap/bc/adt/refactorings", &RequestOptions{
		Method:      http.MethodPost,
		Query:       query,
		Body:        []byte(`<?xml version="1.0" encoding="UTF-8"?>` + body),
		ContentType: "application/*",
		Accept:      "application/*",
	})
	if err != nil {
		return nil, err
	}
	return resp.Body, nil
}

func moveBody(obj *SearchResult, newPackage, transport string) string {
	return `<generic:title>Change Package</generic:title>` +
		`<generic:adtObjectUri>` + escapeXML(obj.URI) + `</generic:adtObjectUri>` +
		`<generic:affectedObjects><generic:affectedObject adtcore:description="` + escapeXML(obj.Description) +
		`" adtcore:name="` + escapeXML(obj.Name) + `" adtcore:packageName="` + escapeXML(obj.PackageName) +
		`" adtcore:type="` + escapeXML(obj.Type) + `" adtcore:uri="` + escapeXML(obj.URI) + `">` +
		`<generic:userContent/><generic:changePackageDelta><generic:newPackage>` + escapeXML(newPackage) +
		`</generic:newPackage></generic:changePackageDelta></generic:affectedObject></generic:affectedObjects>` +
		`<generic:transport>` + escapeXML(transport) + `</generic:transport>` +
		`<generic:ignoreSyntaxErrorsAllowed>false</generic:ignoreSyntaxErrorsAllowed>` +
		`<generic:ignoreSyntaxErrors>false</generic:ignoreSyntaxErrors><generic:userContent/>`
}
