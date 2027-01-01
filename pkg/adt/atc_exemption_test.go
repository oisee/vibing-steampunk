package adt

import (
	"context"
	"encoding/xml"
	"io"
	"net/http"
	"strings"
	"testing"
)

// The elements and their order as published for 758; self-closed elements are valid XML for the empty ones.
const atcExemptionXML = `<?xml version="1.0" encoding="utf-8"?><atcexmpt:exemptionApply xmlns:atcexmpt="http://www.sap.com/adt/atc/exemption"><atcexmpt:exemptionProposal>` +
	`<atcfinding:finding adtcore:uri="/sap/bc/adt/atc/findings/1" adtcore:type="CLAS" adtcore:name="ZCL_DEMO" atcfinding:checkTitle="A &amp; B" atcfinding:messageTitle="SELECT in loop" atcfinding:quickfixInfo="atc:0123,1" xmlns:atcfinding="http://www.sap.com/adt/atc/finding" xmlns:adtcore="http://www.sap.com/adt/core"/>` +
	`<atcexmpt:package>$ZDEMO</atcexmpt:package><atcexmpt:subObject/>` +
	`<atcexmpt:restriction><atcexmpt:thisFinding enabled="true">false</atcexmpt:thisFinding><atcexmpt:rangeOfFindings enabled="true"><atcexmpt:restrictByObject object="true" package="true" subobject="false">object</atcexmpt:restrictByObject><atcexmpt:restrictByCheck check="true" message="true">message</atcexmpt:restrictByCheck></atcexmpt:rangeOfFindings></atcexmpt:restriction>` +
	`<atcexmpt:approver/><atcexmpt:apprIsArea/><atcexmpt:reason></atcexmpt:reason><atcexmpt:validity>U</atcexmpt:validity><atcexmpt:justification/><atcexmpt:notify>never</atcexmpt:notify></atcexmpt:exemptionProposal></atcexmpt:exemptionApply>`

const atcExemptionStatusXML = `<?xml version="1.0" encoding="utf-8"?><atcexmpt:status xmlns:atcexmpt="http://www.sap.com/adt/atc/exemption"><atcexmpt:message>MESSAGE</atcexmpt:message><atcexmpt:type>TYPE</atcexmpt:type></atcexmpt:status>`

var atcExemptionRequest = ATCExemptionRequest{Marker: "atc:0123,1", Approver: "testuser", Reason: "FPOS", Justification: "a < b", Notify: "always"}

// atcExemptionStub answers the GET with proposal and the POST with a status of type statusType.
func atcExemptionStub(t *testing.T, proposal, statusType string, sent *string, opts ...Option) (*Client, *adtRecorder) {
	rec := &adtRecorder{}
	return newStubbedClient(t, rec, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_, _ = io.WriteString(w, proposal)
			return
		}
		b, _ := io.ReadAll(r.Body)
		*sent = string(b)
		_, _ = io.WriteString(w, strings.NewReplacer("TYPE", statusType, "MESSAGE", "SAP says so").Replace(atcExemptionStatusXML))
	}, opts...), rec
}

func TestGetATCExemptionProposal(t *testing.T) {
	sent := ""
	client, rec := atcExemptionStub(t, atcExemptionXML, "S", &sent, WithReadOnly())
	got, err := client.GetATCExemptionProposal(context.Background(), "atc:0123,1")
	want := ATCExemptionProposal{Available: true, ObjectType: "CLAS", ObjectName: "ZCL_DEMO", Package: "$ZDEMO",
		CheckTitle: "A & B", MessageTitle: "SELECT in loop", Notify: "never", ThisFinding: true}
	if err != nil || *got != want {
		t.Fatalf("got %+v, %v", got, err)
	}
	if call := rec.calls[0]; call.path != atcExemptionPath || call.query.Get("markerId") != "atc:0123,1" {
		t.Errorf("sent %+v", call)
	}
}

func TestRequestATCExemption(t *testing.T) {
	sent := ""
	client, rec := atcExemptionStub(t, atcExemptionXML, "S", &sent)
	message, err := client.RequestATCExemption(context.Background(), atcExemptionRequest)
	if err != nil || message != "SAP says so" {
		t.Fatalf("message %q, %v", message, err)
	}
	if call := rec.calls[len(rec.calls)-1]; call.method != http.MethodPost || call.query.Get("markerId") != "atc:0123,1" {
		t.Errorf("sent %+v", call)
	}
	// The proposal goes back whole, with only the filled elements changed.
	_, proposal, _ := strings.Cut(atcExemptionXML, "<atcexmpt:exemptionProposal>")
	proposal, _, _ = strings.Cut(proposal, "</atcexmpt:exemptionApply>")
	want := `<?xml version="1.0" encoding="UTF-8"?><atcexmpt:exemptionProposal xmlns:atcexmpt="http://www.sap.com/adt/atc/exemption">` + strings.NewReplacer(
		`<atcexmpt:thisFinding enabled="true">false<`, `<atcexmpt:thisFinding enabled="true">true<`,
		`<atcexmpt:approver/>`, `<atcexmpt:approver>TESTUSER</atcexmpt:approver>`,
		`<atcexmpt:reason></atcexmpt:reason>`, `<atcexmpt:reason>FPOS</atcexmpt:reason>`,
		`<atcexmpt:justification/>`, `<atcexmpt:justification>a &lt; b</atcexmpt:justification>`,
		`<atcexmpt:notify>never<`, `<atcexmpt:notify>always<`,
	).Replace(proposal)
	if sent != want {
		t.Errorf("sent\n%s\nwant\n%s", sent, want)
	}
	if err := xml.Unmarshal([]byte(sent), new(struct{})); err != nil {
		t.Errorf("the body is no XML: %v", err)
	}
}

func TestRequestATCExemptionRefusals(t *testing.T) {
	noApprover := atcExemptionRequest
	noApprover.Approver = ""
	requested := `<atcexmpt:exemptionApply xmlns:atcexmpt="http://www.sap.com/adt/atc/exemption"><atcexmpt:status><atcexmpt:message>Exemption already requested</atcexmpt:message><atcexmpt:type>I</atcexmpt:type></atcexmpt:status></atcexmpt:exemptionApply>`
	for _, tc := range []struct {
		name, proposal, status, errText string
		req                             ATCExemptionRequest
		opts                            []Option
		requests                        int
	}{
		{"read-only", atcExemptionXML, "S", "blocked by safety", atcExemptionRequest, []Option{WithReadOnly()}, 0},
		{"no approver", atcExemptionXML, "S", "needs an approver", noApprover, nil, 0},
		{"package not allowed", atcExemptionXML, "S", "$ZDEMO", atcExemptionRequest, []Option{WithAllowedPackages("ZOTHER")}, 1},
		{"package unknown", strings.Replace(atcExemptionXML, "$ZDEMO", "", 1), "S", "requires either ObjectURL or Package", atcExemptionRequest, []Option{WithAllowedPackages("$ZDEMO")}, 1},
		{"only a wider range", strings.Replace(atcExemptionXML, `thisFinding enabled="true"`, `thisFinding enabled="false"`, 1), "S", "this finding alone", atcExemptionRequest, nil, 1},
		{"already requested", requested, "S", "already requested", atcExemptionRequest, nil, 1},
		{"incomplete proposal", strings.Replace(atcExemptionXML, `<atcexmpt:approver/>`, "", 1), "S", "lacks an element", atcExemptionRequest, nil, 1},
		{"refused by SAP", atcExemptionXML, "E", "SAP says so", atcExemptionRequest, nil, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sent := ""
			client, rec := atcExemptionStub(t, tc.proposal, tc.status, &sent, tc.opts...)
			_, err := client.RequestATCExemption(context.Background(), tc.req)
			if err == nil || !strings.Contains(err.Error(), tc.errText) {
				t.Errorf("err = %v, want %q", err, tc.errText)
			}
			if (sent != "") != (tc.requests == 2) || (tc.requests == 0) != (len(rec.calls) == 0) {
				t.Errorf("sent %q in %+v", sent, rec.calls)
			}
		})
	}
}
