package adt

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
)

// Live payloads captured from an S/4HANA 2023 system (ADT /dlp resources).
const logpointListFullXML = `<?xml version="1.0" encoding="utf-8"?>
<logpoints:logpointList xmlns:logpoints="http://www.sap.com/adt/categories/dynamiclogpoints"
    xmlns:adtcore="http://www.sap.com/adt/core" xmlns:atom="http://www.w3.org/2005/Atom">
  <logpoint>
    <location>
      <includePosition adtcore:uri="/sap/bc/adt/programs/programs/test_logpoints/source/main#start=27"
        adtcore:type="PROG/P" adtcore:name="TEST_LOGPOINTS                          TEST_LOGPOINTS"/>
      <mainProgram adtcore:uri="/sap/bc/adt/programs/programs/test_logpoints" adtcore:type="PROG/P"
        adtcore:name="TEST_LOGPOINTS"/>
    </location>
    <summary shortInfo="vsp dlp probe [Fields [SY-UNAME], Created By TESTER]" executions="3"
      lastCall="2026-09-01T09:20:00Z" eTag="20260901091209"/>
    <definition description="vsp dlp probe" fields="SY-UNAME FIRST_SELECTED_LANGUAGE" condition="SY-UNAME = 'TESTER'"
      usageType="D" changedBy="TESTER" createdBy="TESTER" changedAt="2026-09-01T09:12:09Z"
      expiresAt="2026-09-01T11:12:08Z"/>
    <activation state="A" activatedBy="TESTER" activeSince="2026-09-01T09:12:09Z"
      activeUntil="2026-09-01T11:12:08Z">
      <users><user name="*"/></users>
      <servers><server name="vhcala4hci_A4H_00"/></servers>
    </activation>
    <atom:link href="/sap/bc/adt/dlp/logpoints/TEST_LOGPOINTS/TEST_LOGPOINTS/27/%25_AAGCSAULCQP5DKN4UYT7XVLBEU" rel="self"/>
    <atom:link href="/sap/bc/adt/dlp/logpoints/TEST_LOGPOINTS/TEST_LOGPOINTS/27/%25_AAGCSAULCQP5DKN4UYT7XVLBEU" rel="edit"/>
  </logpoint>
</logpoints:logpointList>`

const logpointSingleXML = `<?xml version="1.0" encoding="utf-8"?>
<logpoints:logpoint xmlns:logpoints="http://www.sap.com/adt/categories/dynamiclogpoints"
    xmlns:adtcore="http://www.sap.com/adt/core">
  <location>
    <includePosition adtcore:uri="/sap/bc/adt/programs/programs/test_logpoints/source/main#start=27"
      adtcore:type="PROG/P" adtcore:name="TEST_LOGPOINTS                          TEST_LOGPOINTS"/>
    <mainProgram adtcore:uri="/sap/bc/adt/programs/programs/test_logpoints" adtcore:type="PROG/P"
      adtcore:name="TEST_LOGPOINTS"/>
  </location>
  <definition description="vsp dlp probe" fields="SY-UNAME" usageType="D" changedBy="TESTER"
    createdBy="TESTER" changedAt="2026-09-01T09:12:09Z" expiresAt="2026-09-01T11:12:08Z"/>
  <activation state="A" activatedBy="TESTER" activeSince="2026-09-01T09:12:09Z"
    activeUntil="2026-09-01T11:12:08Z"><users><user name="*"/></users></activation>
</logpoints:logpoint>`

func TestParseLogpointList(t *testing.T) {
	logpoints, err := ParseLogpointList([]byte(logpointListFullXML))
	if err != nil {
		t.Fatalf("ParseLogpointList failed: %v", err)
	}
	if len(logpoints) != 1 {
		t.Fatalf("expected 1 logpoint, got %d", len(logpoints))
	}

	lp := logpoints[0]
	// The key is only carried by the self link, and the group id is URL-escaped there.
	if lp.Program != "TEST_LOGPOINTS" || lp.Include != "TEST_LOGPOINTS" || lp.Line != 27 {
		t.Errorf("key = %s/%s:%d, want TEST_LOGPOINTS/TEST_LOGPOINTS:27", lp.Program, lp.Include, lp.Line)
	}
	if lp.GroupID != "%_AAGCSAULCQP5DKN4UYT7XVLBEU" {
		t.Errorf("GroupID = %q, want %q", lp.GroupID, "%_AAGCSAULCQP5DKN4UYT7XVLBEU")
	}
	if lp.Fields != "SY-UNAME FIRST_SELECTED_LANGUAGE" {
		t.Errorf("Fields = %q", lp.Fields)
	}
	if lp.Condition != "SY-UNAME = 'TESTER'" {
		t.Errorf("Condition = %q", lp.Condition)
	}
	if lp.State != LogpointStateActive {
		t.Errorf("State = %q, want %q", lp.State, LogpointStateActive)
	}
	if lp.Executions != 3 {
		t.Errorf("Executions = %d, want 3", lp.Executions)
	}
	if lp.ExpiresAt != "2026-09-01T11:12:08Z" {
		t.Errorf("ExpiresAt = %q", lp.ExpiresAt)
	}
	if len(lp.Users) != 1 || lp.Users[0] != "*" {
		t.Errorf("Users = %v, want [*]", lp.Users)
	}
	if len(lp.Servers) != 1 || lp.Servers[0] != "vhcala4hci_A4H_00" {
		t.Errorf("Servers = %v", lp.Servers)
	}
	if lp.SourceURI != "/sap/bc/adt/programs/programs/test_logpoints/source/main#start=27" {
		t.Errorf("SourceURI = %q", lp.SourceURI)
	}
}

func TestParseLogpointList_Empty(t *testing.T) {
	empty := `<?xml version="1.0" encoding="utf-8"?><logpoints:logpointList ` +
		`xmlns:logpoints="http://www.sap.com/adt/categories/dynamiclogpoints"/>`
	logpoints, err := ParseLogpointList([]byte(empty))
	if err != nil {
		t.Fatalf("ParseLogpointList failed: %v", err)
	}
	if len(logpoints) != 0 {
		t.Errorf("expected 0 logpoints, got %d", len(logpoints))
	}
}

func TestParseLogpointList_InvalidXML(t *testing.T) {
	if _, err := ParseLogpointList([]byte("not xml")); err == nil {
		t.Error("expected error for invalid XML")
	}
}

func TestParseLogpoint_SingleDocumentDerivesKeyFromLocation(t *testing.T) {
	lp, err := ParseLogpoint([]byte(logpointSingleXML))
	if err != nil {
		t.Fatalf("ParseLogpoint failed: %v", err)
	}
	// A single-logpoint document has no atom links, so program/include/line
	// must come from the location block.
	if lp.Program != "TEST_LOGPOINTS" || lp.Include != "TEST_LOGPOINTS" || lp.Line != 27 {
		t.Errorf("key = %s/%s:%d, want TEST_LOGPOINTS/TEST_LOGPOINTS:27", lp.Program, lp.Include, lp.Line)
	}
	if lp.ActivatedBy != "TESTER" {
		t.Errorf("ActivatedBy = %q", lp.ActivatedBy)
	}
}

func TestParseLogpointLogKeys(t *testing.T) {
	keysXML := `<?xml version="1.0" encoding="utf-8"?>
<logs:logKeys xml:base="/sap/bc/adt/dlp/logpoints/TEST_LOGPOINTS/TEST_LOGPOINTS/27/%25_AAG"
    xmlns:logs="http://www.sap.com/adt/categories/dynamiclogpoints/logs"
    xmlns:atom="http://www.w3.org/2005/Atom">
  <progVersion generatedAt="20260901091200">
    <key value="vhcala4hci_A4H_00 TESTER" calls="4" lastCall="2026-09-01T09:30:00Z">
      <atom:link href="/logs/fields/0001/0002/0003" rel="http://www.sap.com/adt/relations/dlp/logfields"/>
      <atom:link href="/sap/bc/adt/runtime/traces/sqltrace/1" rel="http://www.sap.com/adt/relations/dlp/sqltrace"/>
    </key>
    <key value="vhcala4hci_A4H_00 OTHER" calls="1">
      <atom:link href="/logs/fields/0001/0002/0004" rel="http://www.sap.com/adt/relations/dlp/logfields"/>
    </key>
  </progVersion>
</logs:logKeys>`

	keys, err := ParseLogpointLogKeys([]byte(keysXML))
	if err != nil {
		t.Fatalf("ParseLogpointLogKeys failed: %v", err)
	}
	if len(keys) != 2 {
		t.Fatalf("expected 2 keys, got %d", len(keys))
	}
	if keys[0].Value != "vhcala4hci_A4H_00 TESTER" || keys[0].Calls != 4 {
		t.Errorf("keys[0] = %+v", keys[0])
	}
	if keys[0].GeneratedAt != "20260901091200" {
		t.Errorf("keys[0].GeneratedAt = %q", keys[0].GeneratedAt)
	}
	wantFields := "/sap/bc/adt/dlp/logpoints/TEST_LOGPOINTS/TEST_LOGPOINTS/27/%25_AAG/logs/fields/0001/0002/0003"
	if keys[0].FieldsURI != wantFields {
		t.Errorf("keys[0].FieldsURI = %q, want %q", keys[0].FieldsURI, wantFields)
	}
	// Absolute hrefs must not be prefixed with the base again.
	if keys[0].SQLTraceURI != "/sap/bc/adt/runtime/traces/sqltrace/1" {
		t.Errorf("keys[0].SQLTraceURI = %q", keys[0].SQLTraceURI)
	}
	if keys[1].Calls != 1 || keys[1].LastCall != "" {
		t.Errorf("keys[1] = %+v", keys[1])
	}
}

func TestParseLogpointLogKeys_NoEntries(t *testing.T) {
	keys, err := ParseLogpointLogKeys([]byte(
		`<?xml version="1.0" encoding="utf-8"?><logs:logKeys xml:base="" ` +
			`xmlns:logs="http://www.sap.com/adt/categories/dynamiclogpoints/logs"/>`))
	if err != nil {
		t.Fatalf("ParseLogpointLogKeys failed: %v", err)
	}
	if len(keys) != 0 {
		t.Errorf("expected 0 keys, got %d", len(keys))
	}
}

// Value XML shapes written by CL_DLP_RESULT_HANDLER: <e> elementary,
// <s> structure, <t> table, <c> component/row wrapper, t="true" truncated.
func TestParseLogpointLogFields(t *testing.T) {
	fieldsXML := `<?xml version="1.0" encoding="utf-8"?>
<logs:logEntry xmlns:logs="http://www.sap.com/adt/categories/dynamiclogpoints/logs">
  <fieldList>
    <field kind="E" name="SY-INDEX"><value><e v="3" y="I"/></value></field>
    <field kind="E" name="LV_MARKER"><value><e v="logpoint-probe      " y="C(20)"/></value></field>
    <field kind="S" name="LS_ORDER"><value><s><c><e v="0000004711" y="C"/></c><c><e v="000010" y="N"/></c></s></value></field>
    <field kind="T" name="LT_ITEMS"><value><t><c><s><c><e v="10" y="N"/></c><c><e v="A" y="C"/></c></s></c><c><s><c><e v="20" y="N"/></c><c><e v="B" y="C"/></c></s></c></t></value></field>
    <field kind="E" name="LV_LONG"><value><e t="true" v="abc" y="g"/></value></field>
  </fieldList>
</logs:logEntry>`

	fields, err := ParseLogpointLogFields([]byte(fieldsXML))
	if err != nil {
		t.Fatalf("ParseLogpointLogFields failed: %v", err)
	}
	if len(fields) != 5 {
		t.Fatalf("expected 5 fields, got %d", len(fields))
	}

	// Elementary values render as plain text with their ABAP type.
	if fields[0].Name != "SY-INDEX" || fields[0].Value != "3" || fields[0].Type != "I" || fields[0].Kind != "E" {
		t.Errorf("fields[0] = %+v", fields[0])
	}
	// SAP pads character fields; the trailing blanks must go. The type of a
	// character field carries its length, e.g. C(20) (captured live).
	if fields[1].Value != "logpoint-probe" || fields[1].Type != "C(20)" {
		t.Errorf("fields[1] = %+v, want logpoint-probe / C(20)", fields[1])
	}
	// Structures have no component names on the wire, so they render positionally.
	if fields[2].Value != "[0000004711, 000010]" {
		t.Errorf("fields[2].Value = %q", fields[2].Value)
	}
	if fields[2].Type != "" {
		t.Errorf("fields[2].Type = %q, want empty for a structure", fields[2].Type)
	}
	if fields[3].Value != "[[10, A], [20, B]]" {
		t.Errorf("fields[3].Value = %q", fields[3].Value)
	}
	if !fields[4].Truncated || fields[4].Value != "abc..." {
		t.Errorf("fields[4] = %+v, want truncated abc...", fields[4])
	}

	// No raw markup may leak into the rendered values.
	for _, f := range fields {
		if strings.ContainsAny(f.Value, "<>") {
			t.Errorf("field %s still contains markup: %q", f.Name, f.Value)
		}
	}
}

func TestRenderLogpointValue(t *testing.T) {
	tests := []struct {
		name          string
		in            string
		wantValue     string
		wantType      string
		wantTruncated bool
	}{
		{name: "empty", in: "   "},
		{name: "elementary", in: `<e v="3" y="I"/>`, wantValue: "3", wantType: "I"},
		{
			// The writer's own <value> root may or may not survive the ST.
			name: "wrapped in the writer root", in: `<value><e v="X" y="C"/></value>`,
			wantValue: "X", wantType: "C",
		},
		{name: "empty structure", in: `<s/>`, wantValue: "[]"},
		{
			name: "nested structure", in: `<s><c><e v="1" y="I"/></c><c><s><c><e v="2" y="I"/></c></s></c></s>`,
			wantValue: "[1, [2]]",
		},
		{
			name: "truncated table", in: `<t t="true"><c><e v="a" y="C"/></c></t>`,
			wantValue: "[a, ...]", wantTruncated: true,
		},
		{
			// Anything unparsable is handed back untouched rather than dropped.
			name: "not xml", in: "just text", wantValue: "just text",
		},
		// An initial string or a blank character field is a recorded value,
		// not unparsable input: it renders empty and keeps its type.
		{name: "empty string", in: `<e v="" y="g"/>`, wantValue: "", wantType: "g"},
		{name: "space-only character field", in: `<e v="   " y="C"/>`, wantValue: "", wantType: "C"},
		{name: "empty value in the writer root", in: `<value><e v="" y="g"/></value>`, wantValue: "", wantType: "g"},
		{name: "empty component in a structure", in: `<s><c><e v="" y="C"/></c><c><e v="1" y="I"/></c></s>`, wantValue: "[, 1]"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			value, abapType, truncated := RenderLogpointValue(tt.in)
			if value != tt.wantValue {
				t.Errorf("value = %q, want %q", value, tt.wantValue)
			}
			if abapType != tt.wantType {
				t.Errorf("type = %q, want %q", abapType, tt.wantType)
			}
			if truncated != tt.wantTruncated {
				t.Errorf("truncated = %v, want %v", truncated, tt.wantTruncated)
			}
		})
	}
}

func TestParseLogpointCollectionSummary(t *testing.T) {
	// Captured from a live system.
	idle := `<?xml version="1.0" encoding="utf-8"?><logs:collectionSummary collectedLogs="0" ` +
		`xmlns:logs="http://www.sap.com/adt/categories/dynamiclogpoints/logs">` +
		`<success><server name="vhcala4hci_A4H_01"/></success></logs:collectionSummary>`

	summary, err := ParseLogpointCollectionSummary([]byte(idle))
	if err != nil {
		t.Fatalf("ParseLogpointCollectionSummary failed: %v", err)
	}
	if summary.CollectedLogs != 0 {
		t.Errorf("CollectedLogs = %d, want 0", summary.CollectedLogs)
	}
	if len(summary.Success) != 1 || summary.Success[0] != "vhcala4hci_A4H_01" {
		t.Errorf("Success = %v", summary.Success)
	}

	busy := `<?xml version="1.0" encoding="utf-8"?><logs:collectionSummary collectedLogs="7" ` +
		`xmlns:logs="http://www.sap.com/adt/categories/dynamiclogpoints/logs">` +
		`<success><server name="srv01"/></success>` +
		`<unreached><server name="srv02"/></unreached>` +
		`<failed><failure server="srv03" returnCode="8" errorMessage="RFC error"/></failed>` +
		`</logs:collectionSummary>`

	summary, err = ParseLogpointCollectionSummary([]byte(busy))
	if err != nil {
		t.Fatalf("ParseLogpointCollectionSummary failed: %v", err)
	}
	if summary.CollectedLogs != 7 {
		t.Errorf("CollectedLogs = %d, want 7", summary.CollectedLogs)
	}
	if len(summary.Unreached) != 1 || summary.Unreached[0] != "srv02" {
		t.Errorf("Unreached = %v", summary.Unreached)
	}
	if len(summary.Failures) != 1 || summary.Failures[0].Server != "srv03" ||
		summary.Failures[0].ErrorMessage != "RFC error" {
		t.Errorf("Failures = %+v", summary.Failures)
	}
}

func TestParseLogpointLocationCheck(t *testing.T) {
	ok := `<?xml version="1.0" encoding="utf-8"?>
<logpoints:locationCheck possible="true" xmlns:logpoints="http://www.sap.com/adt/categories/dynamiclogpoints"
    xmlns:adtcore="http://www.sap.com/adt/core">
  <location>
    <includePosition adtcore:uri="/sap/bc/adt/programs/programs/test_logpoints/source/main#start=27"/>
    <mainProgram adtcore:uri="/sap/bc/adt/programs/programs/test_logpoints"/>
  </location>
</logpoints:locationCheck>`

	check, err := ParseLogpointLocationCheck([]byte(ok))
	if err != nil {
		t.Fatalf("ParseLogpointLocationCheck failed: %v", err)
	}
	if !check.Possible {
		t.Error("Possible = false, want true")
	}
	if check.SourceURI != "/sap/bc/adt/programs/programs/test_logpoints/source/main#start=27" {
		t.Errorf("SourceURI = %q", check.SourceURI)
	}

	rejected := `<?xml version="1.0" encoding="utf-8"?>
<logpoints:locationCheck possible="false" message="Logpoint creation not possible: comment line"
    xmlns:logpoints="http://www.sap.com/adt/categories/dynamiclogpoints"/>`
	check, err = ParseLogpointLocationCheck([]byte(rejected))
	if err != nil {
		t.Fatalf("ParseLogpointLocationCheck failed: %v", err)
	}
	if check.Possible {
		t.Error("Possible = true, want false")
	}
	if check.Message == "" {
		t.Error("Message is empty")
	}
}

func TestLogpointIDPath(t *testing.T) {
	id := LogpointID{Program: "TEST_LOGPOINTS", Include: "TEST_LOGPOINTS", Line: 27, GroupID: "%_AAGCSAUL"}
	want := "/sap/bc/adt/dlp/logpoints/TEST_LOGPOINTS/TEST_LOGPOINTS/27/%25_AAGCSAUL"
	if got := id.Path(); got != want {
		t.Errorf("Path() = %q, want %q", got, want)
	}
	if !id.IsComplete() {
		t.Error("IsComplete() = false")
	}
	if (LogpointID{Program: "P", Line: 1}).IsComplete() {
		t.Error("IsComplete() = true for incomplete key")
	}
}

func TestParseLogpointURI(t *testing.T) {
	tests := []struct {
		name    string
		uri     string
		want    LogpointID
		wantErr bool
	}{
		{
			name: "escaped group id",
			uri:  "/sap/bc/adt/dlp/logpoints/TEST_LOGPOINTS/TEST_LOGPOINTS/27/%25_AAGCSAUL",
			want: LogpointID{Program: "TEST_LOGPOINTS", Include: "TEST_LOGPOINTS", Line: 27, GroupID: "%_AAGCSAUL"},
		},
		{
			name: "class method include",
			uri:  "/sap/bc/adt/dlp/logpoints/ZCL_A%3D%3D%3D%3DCP/ZCL_A%3D%3D%3D%3DCM001/12/%25_X",
			want: LogpointID{Program: "ZCL_A====CP", Include: "ZCL_A====CM001", Line: 12, GroupID: "%_X"},
		},
		{
			name: "logs sub-resource is stripped",
			uri:  "/sap/bc/adt/dlp/logpoints/P/P/5/%25_X/logs/fields/1/2/3",
			want: LogpointID{Program: "P", Include: "P", Line: 5, GroupID: "%_X"},
		},
		{
			name:    "empty",
			uri:     "",
			wantErr: true,
		},
		{
			name:    "too few segments",
			uri:     "/sap/bc/adt/dlp/logpoints/P/P/5",
			wantErr: true,
		},
		{
			name:    "non-numeric line",
			uri:     "/sap/bc/adt/dlp/logpoints/P/P/x/%25_X",
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseLogpointURI(tt.uri)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("expected error for %q", tt.uri)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseLogpointURI(%q) failed: %v", tt.uri, err)
			}
			if got != tt.want {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestResolveLogpointSourceURI(t *testing.T) {
	tests := []struct {
		name       string
		objectType string
		objName    string
		include    string
		parent     string
		line       int
		want       string
		wantErr    bool
	}{
		{
			name: "PROG defaults when type is empty", objName: "ZTEST", line: 42,
			want: "/sap/bc/adt/programs/programs/ZTEST/source/main#start=42",
		},
		{
			name: "PROG", objectType: "PROG", objName: "ztest", line: 1,
			want: "/sap/bc/adt/programs/programs/ZTEST/source/main#start=1",
		},
		{
			// The DLP URI mapper rejects /includes/main/source/main (verified on S/4HANA).
			name: "CLAS main uses the plain class source", objectType: "CLAS", objName: "ZCL_TEST", line: 10,
			want: "/sap/bc/adt/oo/classes/ZCL_TEST/source/main#start=10",
		},
		{
			name: "CLAS explicit main", objectType: "CLAS", objName: "ZCL_TEST", include: "main", line: 10,
			want: "/sap/bc/adt/oo/classes/ZCL_TEST/source/main#start=10",
		},
		{
			// A class-local include takes no /source/main suffix (verified live).
			name: "CLAS with include", objectType: "CLAS", objName: "ZCL_TEST", include: "testclasses", line: 10,
			want: "/sap/bc/adt/oo/classes/ZCL_TEST/includes/testclasses#start=10",
		},
		{
			name: "INCL", objectType: "INCL", objName: "ZTEST_I01", line: 3,
			want: "/sap/bc/adt/programs/includes/ZTEST_I01/source/main#start=3",
		},
		{
			name: "FUNC", objectType: "FUNC", objName: "Z_FM", parent: "ZFUGR", line: 7,
			want: "/sap/bc/adt/functions/groups/ZFUGR/fmodules/Z_FM/source/main#start=7",
		},
		{name: "FUNC without parent", objectType: "FUNC", objName: "Z_FM", line: 7, wantErr: true},
		{name: "unknown type", objectType: "TABL", objName: "MARA", line: 1, wantErr: true},
		{name: "missing name", objectType: "PROG", line: 1, wantErr: true},
		{name: "missing line", objectType: "PROG", objName: "ZTEST", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ResolveLogpointSourceURI(tt.objectType, tt.objName, tt.include, tt.parent, tt.line)
			if tt.wantErr {
				if err == nil {
					t.Fatal("expected error")
				}
				return
			}
			if err != nil {
				t.Fatalf("ResolveLogpointSourceURI failed: %v", err)
			}
			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestBuildLogpointPayload(t *testing.T) {
	until := time.Date(2026, 9, 1, 11, 12, 8, 0, time.UTC)
	payload := BuildLogpointPayload("/sap/bc/adt/programs/programs/ZTEST/source/main#start=42", &CreateLogpointOptions{
		Description:         "probe",
		Fields:              "SY-UNAME LS_ORDER-VBELN",
		Condition:           "SY-UNAME = 'TESTER'",
		SubKey:              "SY-UNAME",
		RetentionTimeInDays: 3,
		ActiveUntil:         until,
		Users:               []string{"TESTER"},
	})

	for _, want := range []string{
		`xmlns:logpoints="http://www.sap.com/adt/categories/dynamiclogpoints"`,
		`<includePosition adtcore:uri="/sap/bc/adt/programs/programs/ZTEST/source/main#start=42"/>`,
		`fields="SY-UNAME LS_ORDER-VBELN"`,
		`condition="SY-UNAME = &apos;TESTER&apos;"`,
		`subKey="SY-UNAME"`,
		`retentionTimeInDays="3"`,
		`usageType="D"`,
		`<activation state="A" activeUntil="2026-09-01T11:12:08Z">`,
		`<users><user name="TESTER"/></users>`,
	} {
		if !strings.Contains(payload, want) {
			t.Errorf("payload missing %q\npayload: %s", want, payload)
		}
	}
}

func TestBuildLogpointPayload_DefaultsAndInactive(t *testing.T) {
	// Without ActiveUntil a window must still be sent - the server rejects an
	// initial deactivation time ("Deactivation time 0 is in the past").
	payload := BuildLogpointPayload("/sap/bc/adt/programs/programs/ZTEST/source/main#start=1",
		&CreateLogpointOptions{Fields: "SY-UNAME"})
	if !strings.Contains(payload, `state="A" activeUntil="`) {
		t.Errorf("payload has no default activation window: %s", payload)
	}
	if strings.Contains(payload, `condition=`) {
		t.Errorf("empty attributes must be omitted: %s", payload)
	}

	inactive := BuildLogpointPayload("/sap/bc/adt/programs/programs/ZTEST/source/main#start=1",
		&CreateLogpointOptions{Fields: "SY-UNAME", Inactive: true})
	if !strings.Contains(inactive, `<activation state="N"/>`) {
		t.Errorf("inactive payload = %s", inactive)
	}
}

func TestClientCreateLogpoint_MockTransport(t *testing.T) {
	location := "/sap/bc/adt/dlp/logpoints/ZTEST/ZTEST/42/%25_AAGCSAUL"
	mock := &mockHTTPClient{
		responses: []*http.Response{
			// CSRF fetch (HEAD /core/discovery)
			newMockResponse(200, "", map[string]string{"X-CSRF-Token": "tok"}),
			// POST /dlp/logpoints
			newMockResponse(201, "", map[string]string{"Location": location}),
			// GET read-back of the created logpoint
			newMockResponse(200, logpointSingleXML, nil),
		},
	}

	cfg := NewConfig("https://sap.example.com:44300", "user", "pass")
	cfg.Safety = UnrestrictedSafetyConfig()
	client := NewClientWithTransport(cfg, NewTransportWithClient(cfg, mock))

	lp, err := client.CreateLogpoint(context.Background(), &CreateLogpointOptions{
		ObjectType: "PROG",
		ObjectName: "ZTEST",
		Line:       42,
		Fields:     "SY-UNAME",
	})
	if err != nil {
		t.Fatalf("CreateLogpoint failed: %v", err)
	}
	if lp.GroupID != "%_AAGCSAUL" || lp.Line != 42 || lp.Program != "ZTEST" {
		t.Errorf("created logpoint key = %+v", lp.LogpointID)
	}

	// The POST must carry the DLP content type and the location payload.
	var post *http.Request
	for _, req := range mock.requests {
		if req.Method == http.MethodPost {
			post = req
		}
	}
	if post == nil {
		t.Fatal("no POST request issued")
	}
	if ct := post.Header.Get("Content-Type"); ct != ctLogpoint {
		t.Errorf("Content-Type = %q, want %q", ct, ctLogpoint)
	}
	if tok := post.Header.Get("X-CSRF-Token"); tok != "tok" {
		t.Errorf("X-CSRF-Token = %q, want %q", tok, "tok")
	}
}

func TestClientCreateLogpoint_RejectsNonPositiveLine(t *testing.T) {
	tests := []struct {
		name string
		opts CreateLogpointOptions
	}{
		{name: "object without line", opts: CreateLogpointOptions{ObjectType: "PROG", ObjectName: "ZTEST"}},
		{name: "object with line 0", opts: CreateLogpointOptions{ObjectType: "PROG", ObjectName: "ZTEST", Line: 0}},
		{name: "object with negative line", opts: CreateLogpointOptions{ObjectType: "PROG", ObjectName: "ZTEST", Line: -3}},
		{name: "source URI with #start=0", opts: CreateLogpointOptions{SourceURI: "/sap/bc/adt/programs/programs/ztest/source/main#start=0"}},
		{name: "source URI with negative #start", opts: CreateLogpointOptions{SourceURI: "/sap/bc/adt/programs/programs/ztest/source/main#start=-2,1"}},
		{name: "source URI without #start", opts: CreateLogpointOptions{SourceURI: "/sap/bc/adt/programs/programs/ztest/source/main"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mock := &mockHTTPClient{}
			cfg := NewConfig("https://sap.example.com:44300", "user", "pass")
			cfg.Safety = UnrestrictedSafetyConfig()
			client := NewClientWithTransport(cfg, NewTransportWithClient(cfg, mock))

			opts := tt.opts
			if _, err := client.CreateLogpoint(context.Background(), &opts); err == nil {
				t.Fatal("CreateLogpoint succeeded, want an error for a missing or non-positive line")
			}
			for _, req := range mock.requests {
				if req.Method == http.MethodPost {
					t.Errorf("sent %s %s, want no request", req.Method, req.URL.Path)
				}
			}
		})
	}
}

func TestClientDeleteLogpoint_MockTransport(t *testing.T) {
	mock := &mockHTTPClient{
		responses: []*http.Response{
			newMockResponse(200, "", map[string]string{"X-CSRF-Token": "tok"}),
			newMockResponse(200, "", nil),
		},
	}

	cfg := NewConfig("https://sap.example.com:44300", "user", "pass")
	cfg.Safety = UnrestrictedSafetyConfig()
	client := NewClientWithTransport(cfg, NewTransportWithClient(cfg, mock))

	id := LogpointID{Program: "ZTEST", Include: "ZTEST", Line: 42, GroupID: "%_AAGCSAUL"}
	if err := client.DeleteLogpoint(context.Background(), id, false); err != nil {
		t.Fatalf("DeleteLogpoint failed: %v", err)
	}

	var del *http.Request
	for _, req := range mock.requests {
		if req.Method == http.MethodDelete {
			del = req
		}
	}
	if del == nil {
		t.Fatal("no DELETE request issued")
	}
	// The '%' of the group id must survive as '%25' in the request path.
	if !strings.Contains(del.URL.EscapedPath(), "%25_AAGCSAUL") {
		t.Errorf("DELETE path = %q, want escaped group id", del.URL.EscapedPath())
	}
}

func TestClientListLogpoints_IncludeFilterUsesAdtUriQuery(t *testing.T) {
	mock := &mockHTTPClient{
		responses: []*http.Response{
			newMockResponse(200, logpointListFullXML, nil),
		},
	}

	cfg := NewConfig("https://sap.example.com:44300", "user", "pass")
	cfg.Safety = UnrestrictedSafetyConfig()
	client := NewClientWithTransport(cfg, NewTransportWithClient(cfg, mock))

	logpoints, err := client.ListLogpoints(context.Background(), &ListLogpointsOptions{
		ObjectType: "PROG",
		ObjectName: "TEST_LOGPOINTS",
		User:       "tester",
	})
	if err != nil {
		t.Fatalf("ListLogpoints failed: %v", err)
	}
	if len(logpoints) != 1 {
		t.Fatalf("expected 1 logpoint, got %d", len(logpoints))
	}

	req := mock.requests[0]
	if got := req.URL.Query().Get("adtUri"); got == "" {
		t.Error("adtUri query parameter is missing")
	}
	if got := req.URL.Query().Get("user"); got != "TESTER" {
		t.Errorf("user = %q, want TESTER", got)
	}
	// The include-scoped template is registered for the abridged content type.
	if accept := req.Header.Get("Accept"); accept != ctLogpointList {
		t.Errorf("Accept = %q, want %q", accept, ctLogpointList)
	}
}

func TestClientListLogpoints_FullListWithoutFilter(t *testing.T) {
	mock := &mockHTTPClient{
		responses: []*http.Response{newMockResponse(200, logpointListFullXML, nil)},
	}

	cfg := NewConfig("https://sap.example.com:44300", "user", "pass")
	cfg.Safety = UnrestrictedSafetyConfig()
	client := NewClientWithTransport(cfg, NewTransportWithClient(cfg, mock))

	if _, err := client.ListLogpoints(context.Background(), nil); err != nil {
		t.Fatalf("ListLogpoints failed: %v", err)
	}
	if accept := mock.requests[0].Header.Get("Accept"); accept != ctLogpointListFull {
		t.Errorf("Accept = %q, want %q", accept, ctLogpointListFull)
	}
	if mock.requests[0].URL.Query().Get("adtUri") != "" {
		t.Error("adtUri must not be sent for the full list")
	}
}

const emptyLogKeysXML = `<?xml version="1.0" encoding="utf-8"?><logs:logKeys xml:base="" ` +
	`xmlns:logs="http://www.sap.com/adt/categories/dynamiclogpoints/logs"/>`

const collectionSummaryXML = `<?xml version="1.0" encoding="utf-8"?><logs:collectionSummary collectedLogs="2" ` +
	`xmlns:logs="http://www.sap.com/adt/categories/dynamiclogpoints/logs">` +
	`<success><server name="srv01"/></success></logs:collectionSummary>`

// Recorded hits are unreadable until they are transferred out of the kernel RTM
// buffer, so reading logs must collect first unless the caller opts out.
func TestClientGetLogpointLogs_CollectsBeforeReading(t *testing.T) {
	mock := &mockHTTPClient{
		responses: []*http.Response{
			newMockResponse(200, "", map[string]string{"X-CSRF-Token": "tok"}), // CSRF fetch
			newMockResponse(200, collectionSummaryXML, nil),                    // POST /dlp/logs/servers
			newMockResponse(200, emptyLogKeysXML, nil),                         // GET .../logs/keys
		},
	}

	cfg := NewConfig("https://sap.example.com:44300", "user", "pass")
	cfg.Safety = UnrestrictedSafetyConfig()
	client := NewClientWithTransport(cfg, NewTransportWithClient(cfg, mock))

	id := LogpointID{Program: "ZTEST", Include: "ZTEST", Line: 42, GroupID: "%_X"}
	logs, err := client.GetLogpointLogs(context.Background(), id, &LogpointLogsOptions{
		MaxCount:      50,
		IncludeFields: true,
	})
	if err != nil {
		t.Fatalf("GetLogpointLogs failed: %v", err)
	}
	// An empty buffer is a normal outcome, not an error.
	if len(logs.Keys) != 0 {
		t.Errorf("expected 0 keys, got %d", len(logs.Keys))
	}
	if logs.Collected == nil || logs.Collected.CollectedLogs != 2 {
		t.Errorf("Collected = %+v, want the transfer summary", logs.Collected)
	}

	var collect, read *http.Request
	for _, req := range mock.requests {
		switch {
		case req.Method == http.MethodPost && strings.HasSuffix(req.URL.Path, "/dlp/logs/servers"):
			collect = req
		case strings.HasSuffix(req.URL.EscapedPath(), "/logs/keys"):
			read = req
		}
	}
	if collect == nil {
		t.Fatal("no log transfer POST issued")
	}
	if collect.URL.Query().Get("forCurrentServerOnly") != "" {
		t.Error("forCurrentServerOnly must not be sent unless requested")
	}
	if read == nil {
		t.Fatal("no logs/keys request issued")
	}
	if got := read.URL.Query().Get("maxCount"); got != "50" {
		t.Errorf("maxCount = %q, want 50", got)
	}
}

func TestClientGetLogpointLogs_SkipCollect(t *testing.T) {
	mock := &mockHTTPClient{
		responses: []*http.Response{newMockResponse(200, emptyLogKeysXML, nil)},
	}

	cfg := NewConfig("https://sap.example.com:44300", "user", "pass")
	cfg.Safety = UnrestrictedSafetyConfig()
	client := NewClientWithTransport(cfg, NewTransportWithClient(cfg, mock))

	id := LogpointID{Program: "ZTEST", Include: "ZTEST", Line: 42, GroupID: "%_X"}
	logs, err := client.GetLogpointLogs(context.Background(), id, &LogpointLogsOptions{SkipCollect: true})
	if err != nil {
		t.Fatalf("GetLogpointLogs failed: %v", err)
	}
	if logs.Collected != nil {
		t.Errorf("Collected = %+v, want nil when the transfer is skipped", logs.Collected)
	}
	for _, req := range mock.requests {
		if req.Method == http.MethodPost {
			t.Errorf("unexpected POST %s with SkipCollect", req.URL.Path)
		}
	}
}

func TestClientGetLogpointLogs_CollectCurrentServerOnly(t *testing.T) {
	mock := &mockHTTPClient{
		responses: []*http.Response{
			newMockResponse(200, "", map[string]string{"X-CSRF-Token": "tok"}),
			newMockResponse(200, collectionSummaryXML, nil),
			newMockResponse(200, emptyLogKeysXML, nil),
		},
	}

	cfg := NewConfig("https://sap.example.com:44300", "user", "pass")
	cfg.Safety = UnrestrictedSafetyConfig()
	client := NewClientWithTransport(cfg, NewTransportWithClient(cfg, mock))

	id := LogpointID{Program: "ZTEST", Include: "ZTEST", Line: 42, GroupID: "%_X"}
	if _, err := client.GetLogpointLogs(context.Background(), id, &LogpointLogsOptions{
		CollectCurrentServerOnly: true,
		ForCurrentServerOnly:     true,
	}); err != nil {
		t.Fatalf("GetLogpointLogs failed: %v", err)
	}

	for _, req := range mock.requests {
		if req.Method == http.MethodPost && strings.HasSuffix(req.URL.Path, "/dlp/logs/servers") {
			if got := req.URL.Query().Get("forCurrentServerOnly"); got != "true" {
				t.Errorf("forCurrentServerOnly = %q, want true", got)
			}
			return
		}
	}
	t.Fatal("no log transfer POST issued")
}

func TestClientCollectLogpointLogs(t *testing.T) {
	mock := &mockHTTPClient{
		responses: []*http.Response{
			newMockResponse(200, "", map[string]string{"X-CSRF-Token": "tok"}),
			newMockResponse(200, collectionSummaryXML, nil),
		},
	}

	cfg := NewConfig("https://sap.example.com:44300", "user", "pass")
	cfg.Safety = UnrestrictedSafetyConfig()
	client := NewClientWithTransport(cfg, NewTransportWithClient(cfg, mock))

	summary, err := client.CollectLogpointLogs(context.Background(), true)
	if err != nil {
		t.Fatalf("CollectLogpointLogs failed: %v", err)
	}
	if summary.CollectedLogs != 2 || len(summary.Success) != 1 {
		t.Errorf("summary = %+v", summary)
	}

	post := mock.requests[len(mock.requests)-1]
	if post.Method != http.MethodPost || !strings.HasSuffix(post.URL.Path, "/dlp/logs/servers") {
		t.Errorf("request = %s %s", post.Method, post.URL.Path)
	}
	if accept := post.Header.Get("Accept"); accept != ctLogServers {
		t.Errorf("Accept = %q, want %q", accept, ctLogServers)
	}
	if tok := post.Header.Get("X-CSRF-Token"); tok != "tok" {
		t.Errorf("X-CSRF-Token = %q", tok)
	}
}

// The list endpoint's own forceRtmUpdate does not surface buffered hits, so the
// transfer has to run alongside it.
func TestClientListLogpoints_ForceRTMUpdateCollectsFirst(t *testing.T) {
	mock := &mockHTTPClient{
		responses: []*http.Response{
			newMockResponse(200, "", map[string]string{"X-CSRF-Token": "tok"}),
			newMockResponse(200, collectionSummaryXML, nil),
			newMockResponse(200, logpointListFullXML, nil),
		},
	}

	cfg := NewConfig("https://sap.example.com:44300", "user", "pass")
	cfg.Safety = UnrestrictedSafetyConfig()
	client := NewClientWithTransport(cfg, NewTransportWithClient(cfg, mock))

	if _, err := client.ListLogpoints(context.Background(), &ListLogpointsOptions{ForceRTMUpdate: true}); err != nil {
		t.Fatalf("ListLogpoints failed: %v", err)
	}

	sawCollect := false
	for _, req := range mock.requests {
		if req.Method == http.MethodPost && strings.HasSuffix(req.URL.Path, "/dlp/logs/servers") {
			sawCollect = true
		}
	}
	if !sawCollect {
		t.Error("force_rtm_update must trigger the RTM-to-database transfer")
	}

	list := mock.requests[len(mock.requests)-1]
	if got := list.URL.Query().Get("forceRtmUpdate"); got != "true" {
		t.Errorf("forceRtmUpdate = %q, want true", got)
	}
}

func TestClientLogpoints_ReadOnlySafetyBlocksWrites(t *testing.T) {
	cfg := NewConfig("https://sap.example.com:44300", "user", "pass")
	cfg.Safety = DefaultSafetyConfig() // read-only
	client := NewClientWithTransport(cfg, NewTransportWithClient(cfg, &mockHTTPClient{}))

	if _, err := client.CreateLogpoint(context.Background(), &CreateLogpointOptions{
		ObjectName: "ZTEST", Line: 1, Fields: "SY-UNAME",
	}); err == nil {
		t.Error("CreateLogpoint must be blocked in read-only mode")
	}

	id := LogpointID{Program: "ZTEST", Include: "ZTEST", Line: 1, GroupID: "%_X"}
	if err := client.DeleteLogpoint(context.Background(), id, false); err == nil {
		t.Error("DeleteLogpoint must be blocked in read-only mode")
	}
}

func TestDescribeLogpointError(t *testing.T) {
	forbidden := &APIError{StatusCode: 403, Message: "denied", Path: logpointsPath}
	if got := describeLogpointError(forbidden).Error(); !strings.Contains(got, "CL_DLP_AUTHORITY") {
		t.Errorf("403 should carry the authorization hint, got %q", got)
	}

	// A logpoint that genuinely does not exist must not be blamed on authorizations.
	notFound := &APIError{
		StatusCode: 404,
		Message:    `<exc:exception><type id="ExceptionResourceNotFound"/></exc:exception>`,
		Path:       logpointsPath + "/P/P/1/%25_X",
	}
	if got := describeLogpointError(notFound).Error(); strings.Contains(got, "CL_DLP_AUTHORITY") {
		t.Errorf("resource-not-found must stay unannotated, got %q", got)
	}

	// A 404 on the collection itself means the resources are not registered.
	unregistered := &APIError{StatusCode: 404, Message: "Not Found", Path: logpointsPath}
	if got := describeLogpointError(unregistered).Error(); !strings.Contains(got, "CL_DLP_AUTHORITY") {
		t.Errorf("unregistered collection should carry the hint, got %q", got)
	}

	plain := errTestSentinel
	if describeLogpointError(plain) != plain {
		t.Error("non-API errors must be returned unchanged")
	}
}

var errTestSentinel = errors.New("boom")
