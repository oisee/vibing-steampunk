package adt

import (
	"context"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func TestGetCDSTestCases(t *testing.T) {
	const body = `<?xml version="1.0" encoding="utf-8"?><cdstestcases:root xmlns:cdstestcases="http://www.sap.com/adt/dbtestdoubles/cds/testcases"><cdstestcases:cds>I_CURRENCY</cdstestcases:cds><cdstestcases:testCases>` +
		`<cdstestcases:testCase><cdstestcases:title>Test cast(tcurc.isocd  as isocd_cds)</cdstestcases:title><cdstestcases:testMethod>cast_tcurc_isocd_as</cdstestcases:testMethod><cdstestcases:description>Test result of CAST expression : cast(tcurc.isocd  as isocd_cds) in the CDS View.</cdstestcases:description><cdstestcases:semanticType>CAST</cdstestcases:semanticType><cdstestcases:calculatedField>CURRENCYISOCODE</cdstestcases:calculatedField></cdstestcases:testCase>` +
		`<cdstestcases:testCase><cdstestcases:title>Calculate DECIMALS field</cdstestcases:title><cdstestcases:testMethod>calculate_decimals_field</cdstestcases:testMethod><cdstestcases:description>Test calculation of DECIMALS field.</cdstestcases:description><cdstestcases:semanticType>CALCULATION</cdstestcases:semanticType><cdstestcases:calculatedField>DECIMALS</cdstestcases:calculatedField></cdstestcases:testCase>` +
		`<cdstestcases:testCase><cdstestcases:title>When tcurc.waers EQUALS tcurx.currkey in LEFT OUTER JOIN</cdstestcases:title><cdstestcases:testMethod>waers_eq_currkey</cdstestcases:testMethod><cdstestcases:description>JOIN</cdstestcases:description><cdstestcases:semanticType>JOIN</cdstestcases:semanticType><cdstestcases:conditionScenario>POSITIVE</cdstestcases:conditionScenario></cdstestcases:testCase>` +
		`</cdstestcases:testCases></cdstestcases:root>`
	c := newStubbedClient(t, &adtRecorder{}, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/sap/bc/adt/aunit/dbtestdoubles/cds/testcases" || r.URL.Query().Get("ddlsourceName") != "I_CURRENCY" {
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, body)
	})
	got, err := c.GetCDSTestCases(context.Background(), "i_currency")
	want := []CDSTestCase{
		{Title: "Test cast(tcurc.isocd  as isocd_cds)", TestMethod: "cast_tcurc_isocd_as", Description: "Test result of CAST expression : cast(tcurc.isocd  as isocd_cds) in the CDS View.", SemanticType: "CAST", CalculatedField: "CURRENCYISOCODE"},
		{Title: "Calculate DECIMALS field", TestMethod: "calculate_decimals_field", Description: "Test calculation of DECIMALS field.", SemanticType: "CALCULATION", CalculatedField: "DECIMALS"},
		{Title: "When tcurc.waers EQUALS tcurx.currkey in LEFT OUTER JOIN", TestMethod: "waers_eq_currkey", Description: "JOIN", SemanticType: "JOIN", ConditionScenario: "POSITIVE"},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, err %v", got, err)
	}
	if _, err := c.GetCDSTestCases(context.Background(), "ZOTHER"); err == nil || !strings.Contains(err.Error(), "8.16") {
		t.Errorf("err = %v, want the release named", err)
	}
}
