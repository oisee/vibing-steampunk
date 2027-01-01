package adt

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

const atcExemptionPath = "/sap/bc/adt/atc/exemptions/apply"

// ATCExemptionProposal is what SAP would exempt for one ATC finding. Without a proposal only
// Status and Message are set, for example when the exemption was already requested.
type ATCExemptionProposal struct {
	Available     bool   `json:"available"`
	Status        string `json:"status,omitempty"` // SAP message type: S, I, W
	Message       string `json:"message,omitempty"`
	ObjectType    string `json:"objectType,omitempty"`
	ObjectName    string `json:"objectName,omitempty"`
	Package       string `json:"package,omitempty"`
	CheckTitle    string `json:"checkTitle,omitempty"`
	MessageTitle  string `json:"messageTitle,omitempty"`
	Approver      string `json:"approver,omitempty"`
	Reason        string `json:"reason,omitempty"`
	Justification string `json:"justification,omitempty"`
	Notify        string `json:"notify,omitempty"`
	ValidUntil    string `json:"validUntil,omitempty"`
	// ThisFinding says that SAP allows an exemption of this finding alone.
	ThisFinding bool `json:"thisFinding"`
}

// ATCExemptionRequest is a request to exempt one finding.
type ATCExemptionRequest struct {
	Marker        string // quickfixInfo of the finding
	Approver      string
	Reason        string // an id from GetATCCustomizing, such as FPOS
	Justification string
	Notify        string // never, on_rejection or always; empty keeps SAP's proposal
}

// GetATCExemptionProposal reads the exemption proposal for a finding. marker is its quickfixInfo.
func (c *Client) GetATCExemptionProposal(ctx context.Context, marker string) (*ATCExemptionProposal, error) {
	if err := c.checkSafety(OpRead, "GetATCExemptionProposal"); err != nil {
		return nil, err
	}
	proposal, _, err := c.readATCExemptionProposal(ctx, marker)
	return proposal, err
}

// RequestATCExemption asks the approver to exempt one finding and returns SAP's message.
func (c *Client) RequestATCExemption(ctx context.Context, req ATCExemptionRequest) (string, error) {
	const opName = "RequestATCExemption"
	if err := c.checkSafety(OpCreate, opName); err != nil {
		return "", err
	}
	approver, reason := strings.ToUpper(strings.TrimSpace(req.Approver)), strings.TrimSpace(req.Reason)
	if approver == "" || reason == "" {
		return "", fmt.Errorf("an exemption request needs an approver and a reason")
	}
	if !slices.Contains([]string{"", "never", "on_rejection", "always"}, req.Notify) {
		return "", fmt.Errorf("unknown notify %q: use never, on_rejection or always", req.Notify)
	}

	proposal, body, err := c.readATCExemptionProposal(WithFreshReads(ctx), req.Marker)
	if err != nil {
		return "", err
	}
	if !proposal.Available {
		return "", fmt.Errorf("SAP offers no exemption for this finding: %s", proposal.Message)
	}
	// SAP derives the package from the marker too, so the gate judges the object SAP will exempt.
	if err := c.checkMutation(ctx, MutationContext{Op: OpCreate, OpName: opName, Package: proposal.Package}); err != nil {
		return "", err
	}
	// Without this finding SAP would exempt a wider range.
	if !proposal.ThisFinding {
		return "", fmt.Errorf("SAP does not allow an exemption of this finding alone")
	}

	values := map[string]string{
		"approver":                approver,
		"reason":                  reason,
		"justification":           req.Justification,
		"restriction/thisFinding": "true",
	}
	if req.Notify != "" {
		values["notify"] = req.Notify
	}
	filled, err := fillATCExemptionProposal(body, values)
	if err != nil {
		return "", err
	}
	resp, err := c.transport.Request(ctx, atcExemptionPath, &RequestOptions{
		Method:      http.MethodPost,
		Query:       url.Values{"markerId": {req.Marker}},
		Body:        filled,
		ContentType: "application/atc.xmptprop.v1+xml",
		Accept:      "application/atc.xmpt.v1+xml, application/atc.xmptprop.v1+xml",
	})
	if err != nil {
		return "", fmt.Errorf("requesting the ATC exemption: %w", err)
	}
	var status struct {
		XMLName xml.Name `xml:"status"`
		Type    string   `xml:"type"`
		Message string   `xml:"message"`
	}
	if err := xml.Unmarshal(resp.Body, &status); err != nil {
		return "", fmt.Errorf("parsing the answer to the ATC exemption request: %w", err)
	}
	// A refusal is an HTTP 200 as well; only the type tells.
	if status.Type != "S" {
		return "", fmt.Errorf("SAP did not accept the ATC exemption request (type %q): %s", status.Type, status.Message)
	}
	return status.Message, nil
}

// readATCExemptionProposal returns the proposal and the XML it came in.
func (c *Client) readATCExemptionProposal(ctx context.Context, marker string) (*ATCExemptionProposal, []byte, error) {
	if marker == "" {
		return nil, nil, fmt.Errorf("the marker of the finding (quickfixInfo in the ATC result) is required")
	}
	resp, err := c.transport.Request(ctx, atcExemptionPath, &RequestOptions{
		Method: http.MethodGet,
		Query:  url.Values{"markerId": {marker}},
		Accept: "application/atc.xmptapp.v1+xml",
	})
	if err != nil {
		return nil, nil, fmt.Errorf("reading the ATC exemption proposal: %w", err)
	}
	var apply struct {
		XMLName xml.Name `xml:"exemptionApply"`
		Status  struct {
			Type    string `xml:"type"`
			Message string `xml:"message"`
		} `xml:"status"`
		Proposal *struct {
			Finding struct {
				Type         string `xml:"type,attr"`
				Name         string `xml:"name,attr"`
				CheckTitle   string `xml:"checkTitle,attr"`
				MessageTitle string `xml:"messageTitle,attr"`
			} `xml:"finding"`
			Package     string `xml:"package"`
			ThisFinding struct {
				Enabled string `xml:"enabled,attr"`
			} `xml:"restriction>thisFinding"`
			Approver      string `xml:"approver"`
			Reason        string `xml:"reason"`
			Justification string `xml:"justification"`
			Notify        string `xml:"notify"`
			ValidUntil    string `xml:"validUntil"`
		} `xml:"exemptionProposal"`
	}
	if err := xml.Unmarshal(resp.Body, &apply); err != nil {
		return nil, nil, fmt.Errorf("parsing the ATC exemption proposal: %w", err)
	}
	if slices.Contains([]string{"E", "A", "X"}, apply.Status.Type) {
		return nil, nil, fmt.Errorf("SAP refused the ATC exemption proposal: %s", apply.Status.Message)
	}
	result := &ATCExemptionProposal{Status: apply.Status.Type, Message: apply.Status.Message}
	if p := apply.Proposal; p != nil {
		result.Available = true
		result.ObjectType, result.ObjectName = p.Finding.Type, p.Finding.Name
		result.CheckTitle, result.MessageTitle = p.Finding.CheckTitle, p.Finding.MessageTitle
		result.Package = strings.TrimSpace(p.Package)
		result.Approver, result.Reason = p.Approver, p.Reason
		result.Justification, result.Notify = p.Justification, p.Notify
		result.ValidUntil = p.ValidUntil
		result.ThisFinding = p.ThisFinding.Enabled == "true"
	}
	return result, resp.Body, nil
}

// fillATCExemptionProposal cuts the exemptionProposal element out of SAP's answer and sets the
// text of the elements in values, keyed by their path below it. Everything else stays as SAP sent
// it: SAP wants the whole proposal back, and releases differ in its elements.
func fillATCExemptionProposal(body []byte, values map[string]string) ([]byte, error) {
	const root = "exemptionApply/exemptionProposal"
	qualified := func(n xml.Name) string {
		if n.Space == "" {
			return n.Local
		}
		return n.Space + ":" + n.Local
	}
	out := bytes.NewBufferString(`<?xml version="1.0" encoding="UTF-8"?>`)
	var path []string
	var namespaces []xml.Attr // declared on the envelope
	copied := int64(-1)       // end of the input already handled; -1 before the proposal
	filled := 0
	dec := xml.NewDecoder(bytes.NewReader(body))
	for {
		start := dec.InputOffset()
		token, err := dec.RawToken()
		if err == io.EOF {
			return nil, fmt.Errorf("the ATC exemption proposal is incomplete")
		}
		if err != nil {
			return nil, fmt.Errorf("reading the ATC exemption proposal: %w", err)
		}
		end := dec.InputOffset()
		switch t := token.(type) {
		case xml.StartElement:
			path = append(path, t.Name.Local)
			at := strings.Join(path, "/")
			if len(path) == 1 {
				for _, a := range t.Attr {
					if a.Name.Space == "xmlns" || qualified(a.Name) == "xmlns" {
						namespaces = append(namespaces, a)
					}
				}
			}
			if at == root {
				name := "<" + qualified(t.Name)
				out.WriteString(name)
				for _, ns := range namespaces {
					if !slices.ContainsFunc(t.Attr, func(a xml.Attr) bool { return a.Name == ns.Name }) {
						fmt.Fprintf(out, ` %s="%s"`, qualified(ns.Name), escapeXML(ns.Value))
					}
				}
				copied = start + int64(len(name))
			} else if value, ok := values[strings.TrimPrefix(at, root+"/")]; ok && copied >= 0 {
				out.Write(body[copied:start])
				tag := bytes.TrimSuffix(bytes.TrimSuffix(body[start:end], []byte(">")), []byte("/"))
				fmt.Fprintf(out, "%s>%s</%s>", tag, escapeXML(value), qualified(t.Name))
				filled++
			}
		case xml.EndElement:
			at := strings.Join(path, "/")
			if len(path) > 0 {
				path = path[:len(path)-1]
			}
			if at == root {
				out.Write(body[copied:end])
				if filled != len(values) {
					return nil, fmt.Errorf("the ATC exemption proposal lacks an element to fill in")
				}
				return out.Bytes(), nil
			}
			if _, ok := values[strings.TrimPrefix(at, root+"/")]; ok && copied >= 0 {
				copied = end
			}
		}
	}
}
