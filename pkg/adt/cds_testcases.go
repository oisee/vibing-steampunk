package adt

import (
	"context"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// CDSTestCase is a unit test case SAP suggests for a CDS view.
type CDSTestCase struct {
	Title       string `json:"title" xml:"title"`
	TestMethod  string `json:"testMethod" xml:"testMethod"`
	Description string `json:"description" xml:"description"`
	// SemanticType says what the case covers, e.g. CALCULATION or CAST; NONE is the view as a whole.
	SemanticType    string `json:"semanticType" xml:"semanticType"`
	CalculatedField string `json:"calculatedField,omitempty" xml:"calculatedField"`
	// ConditionScenario is POSITIVE or NEGATIVE for a JOIN case: the condition holds or not.
	ConditionScenario string `json:"conditionScenario,omitempty" xml:"conditionScenario"`
}

// GetCDSTestCases lists the test cases SAP derives from an active CDS view, for a test class that uses
// the CDS test double framework. SAP_BASIS 8.16 and later.
func (c *Client) GetCDSTestCases(ctx context.Context, view string) ([]CDSTestCase, error) {
	if err := c.checkSafety(OpRead, "GetCDSTestCases"); err != nil {
		return nil, err
	}
	view = strings.ToUpper(view)
	resp, err := c.transport.Request(ctx, "/sap/bc/adt/aunit/dbtestdoubles/cds/testcases", &RequestOptions{
		Method: http.MethodGet,
		Query:  url.Values{"ddlsourceName": {view}},
		Accept: "application/vnd.sap.adt.aunit.dbtestdoubles.cds.testcases.v1+xml",
	})
	if IsNotFoundError(err) {
		return nil, fmt.Errorf("this system does not suggest CDS test cases (SAP_BASIS 8.16 and later do): %w", err)
	}
	if err != nil {
		return nil, fmt.Errorf("getting test cases for %s: %w", view, err)
	}
	var doc struct {
		XMLName xml.Name      `xml:"root"`
		Cases   []CDSTestCase `xml:"testCases>testCase"`
	}
	if err := xml.Unmarshal(resp.Body, &doc); err != nil {
		return nil, fmt.Errorf("parsing the test cases for %s: %w", view, err)
	}
	return append([]CDSTestCase{}, doc.Cases...), nil
}
