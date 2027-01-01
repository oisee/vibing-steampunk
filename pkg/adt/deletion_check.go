package adt

import (
	"context"
	"encoding/xml"
	"fmt"
	"net/http"
	"strings"
)

// DeletionCheck is SAP's answer to whether an object can be deleted.
type DeletionCheck struct {
	Type      string `json:"type"`
	Name      string `json:"name"`
	Package   string `json:"package,omitempty"`
	Deletable bool   `json:"deletable"`
	// Uses of the object from outside: strong ones break when it is gone.
	StrongReferences int    `json:"strongReferences"`
	WeakReferences   int    `json:"weakReferences"`
	LockedBy         string `json:"lockedBy,omitempty"`
	// Transport is the request that holds the object.
	Transport string            `json:"transport,omitempty"`
	Messages  []DeletionMessage `json:"messages,omitempty"`
	// Included objects are deleted together with this one.
	Included []DeletionCheck `json:"included,omitempty"`
}

// DeletionMessage is a message of the deletion check: S, W or E.
type DeletionMessage struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type deletionObjectXML struct {
	Type      string `xml:"type,attr"`
	Name      string `xml:"name,attr"`
	Package   string `xml:"packageName,attr"`
	Deletable bool   `xml:"isDeletable,attr"`
	Strong    int    `xml:"externalStrongReferences,attr"`
	Weak      int    `xml:"externalWeakReferences,attr"`
	LockUser  string `xml:"lockUser"`
	Transport string `xml:"lockingTransport>lockingTransport>trkorr"`
	Messages  []struct {
		Type string `xml:"type,attr"`
		Text string `xml:"text"`
	} `xml:"message"`
	Included []deletionObjectXML `xml:"includedObject"`
}

func (x deletionObjectXML) check() DeletionCheck {
	check := DeletionCheck{
		Type: x.Type, Name: x.Name, Package: x.Package, Deletable: x.Deletable,
		StrongReferences: x.Strong, WeakReferences: x.Weak, LockedBy: x.LockUser, Transport: x.Transport,
	}
	for _, m := range x.Messages {
		if text := strings.TrimSpace(m.Text); text != "" {
			check.Messages = append(check.Messages, DeletionMessage{Type: m.Type, Text: text})
		}
	}
	for _, child := range x.Included {
		check.Included = append(check.Included, child.check())
	}
	return check
}

// CheckDeletion asks SAP whether the object can be deleted. Nothing is deleted.
func (c *Client) CheckDeletion(ctx context.Context, objectURL string) (*DeletionCheck, error) {
	if err := c.checkSafety(OpRead, "CheckDeletion"); err != nil {
		return nil, err
	}
	resp, err := c.transport.Request(ctx, "/sap/bc/adt/deletion/check", &RequestOptions{
		Method: http.MethodPost,
		Body: []byte(`<?xml version="1.0" encoding="UTF-8"?>
<del:checkRequest xmlns:del="http://www.sap.com/adt/deletion" xmlns:adtcore="http://www.sap.com/adt/core">
  <del:object adtcore:uri="` + escapeXML(objectURL) + `"/>
</del:checkRequest>`),
		ContentType: "application/vnd.sap.adt.deletion.check.request.v1+xml",
		Accept:      "application/vnd.sap.adt.deletion.check.response.v1+xml",
	})
	if err != nil {
		return nil, fmt.Errorf("checking the deletion of %s: %w", objectURL, err)
	}
	var doc struct {
		Objects []deletionObjectXML `xml:"object"`
	}
	if err := xml.Unmarshal(resp.Body, &doc); err != nil {
		return nil, fmt.Errorf("parsing the deletion check of %s: %w", objectURL, err)
	}
	if len(doc.Objects) != 1 {
		return nil, fmt.Errorf("the deletion check of %s names %d objects, want 1", objectURL, len(doc.Objects))
	}
	check := doc.Objects[0].check()
	return &check, nil
}
