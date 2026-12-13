package adt

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// mockTransportClient is a mock for testing the ADT client.
type mockTransportClient struct {
	responses map[string]*http.Response
	requests  []*http.Request
}

func (m *mockTransportClient) Do(req *http.Request) (*http.Response, error) {
	m.requests = append(m.requests, req)

	// Match by path
	path := req.URL.Path
	if resp, ok := m.responses[path]; ok {
		return resp, nil
	}

	// Check for partial matches (for CSRF fetch)
	for key, resp := range m.responses {
		if strings.Contains(path, key) {
			return resp, nil
		}
	}

	return &http.Response{
		StatusCode: http.StatusNotFound,
		Body:       io.NopCloser(strings.NewReader("Not found")),
		Header:     http.Header{},
	}, nil
}

func newTestResponse(body string) *http.Response {
	return &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader(body)),
		Header:     http.Header{"X-CSRF-Token": []string{"test-token"}},
	}
}

func newSearchResponse(uri, objType, name, pkg string) *http.Response {
	return newTestResponse(`<?xml version="1.0" encoding="UTF-8"?>
<adtcore:objectReferences xmlns:adtcore="http://www.sap.com/adt/core">
  <adtcore:objectReference adtcore:uri="` + uri + `" adtcore:type="` + objType + `" adtcore:name="` + name + `" adtcore:packageName="` + pkg + `"/>
</adtcore:objectReferences>`)
}

func TestClient_SearchObject(t *testing.T) {
	searchResponse := `<?xml version="1.0" encoding="UTF-8"?>
<adtcore:objectReferences xmlns:adtcore="http://www.sap.com/adt/core">
  <adtcore:objectReference adtcore:uri="/sap/bc/adt/programs/programs/ztest" adtcore:type="PROG/P" adtcore:name="ZTEST" adtcore:packageName="$TMP"/>
</adtcore:objectReferences>`

	mock := &mockTransportClient{
		responses: map[string]*http.Response{
			"search":    newTestResponse(searchResponse),
			"discovery": newTestResponse("OK"),
		},
	}

	cfg := NewConfig("https://sap.example.com:44300", "user", "pass")
	transport := NewTransportWithClient(cfg, mock)
	client := NewClientWithTransport(cfg, transport)

	results, err := client.SearchObject(context.Background(), "ZTEST*", 10)
	if err != nil {
		t.Fatalf("SearchObject failed: %v", err)
	}

	if len(results) != 1 {
		t.Fatalf("Expected 1 result, got %d", len(results))
	}

	if results[0].Name != "ZTEST" {
		t.Errorf("Name = %v, want ZTEST", results[0].Name)
	}
}

func TestCanonicalObjectType(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		// Short forms expand to ADT-canonical group codes
		{"CLAS", "CLAS/OC"},
		{"INTF", "INTF/OI"},
		{"PROG", "PROG/P"},
		{"INCL", "PROG/I"},
		{"FUGR", "FUGR/F"},
		{"FUNC", "FUGR/FF"},
		{"TABL", "TABL/DT"},
		{"DTEL", "DTEL/DE"},
		{"DOMA", "DOMA/DD"},
		{"TTYP", "TTYP/DA"},
		{"ENQU", "ENQU/DL"},
		{"DDLS", "DDLS/DF"},
		{"MSAG", "MSAG/N"},
		{"TRAN", "TRAN/T"},
		// Case-insensitive
		{"clas", "CLAS/OC"},
		// Empty stays empty (means "any type")
		{"", ""},
		// Already-canonical and unknown values pass through verbatim
		{"CLAS/OC", "CLAS/OC"},
		{"ZCUSTOM/XX", "ZCUSTOM/XX"},
	}
	for _, tc := range cases {
		if got := CanonicalObjectType(tc.in); got != tc.want {
			t.Errorf("CanonicalObjectType(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestClient_SearchObjectByType_QueryParams(t *testing.T) {
	emptyResponse := `<?xml version="1.0" encoding="UTF-8"?>
<adtcore:objectReferences xmlns:adtcore="http://www.sap.com/adt/core"/>`

	cases := []struct {
		name        string
		objectType  string
		wantPresent bool
		wantValue   string
	}{
		{"with type sends objectType param", "CLAS/OC", true, "CLAS/OC"},
		{"empty type omits objectType param", "", false, ""},
		{"short form CLAS expands to CLAS/OC", "CLAS", true, "CLAS/OC"},
		{"short form FUNC expands to FUGR/FF", "FUNC", true, "FUGR/FF"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mock := &mockTransportClient{
				responses: map[string]*http.Response{
					"search":    newTestResponse(emptyResponse),
					"discovery": newTestResponse("OK"),
				},
			}

			cfg := NewConfig("https://sap.example.com:44300", "user", "pass")
			transport := NewTransportWithClient(cfg, mock)
			client := NewClientWithTransport(cfg, transport)

			if _, err := client.SearchObjectByType(context.Background(), "Z*", tc.objectType, 50); err != nil {
				t.Fatalf("SearchObjectByType failed: %v", err)
			}

			var searchReq *http.Request
			for _, r := range mock.requests {
				if strings.Contains(r.URL.Path, "informationsystem/search") {
					searchReq = r
					break
				}
			}
			if searchReq == nil {
				t.Fatalf("no search request captured (got %d requests)", len(mock.requests))
			}

			q := searchReq.URL.Query()
			if got := q.Get("query"); got != "Z*" {
				t.Errorf("query = %q, want %q", got, "Z*")
			}
			if got := q.Get("maxResults"); got != "50" {
				t.Errorf("maxResults = %q, want %q", got, "50")
			}
			values, present := q["objectType"]
			if present != tc.wantPresent {
				t.Errorf("objectType present = %v, want %v (values=%v)", present, tc.wantPresent, values)
			}
			if tc.wantPresent && (len(values) == 0 || values[0] != tc.wantValue) {
				t.Errorf("objectType = %v, want %q", values, tc.wantValue)
			}
		})
	}
}

func TestClient_CheckObjectPackageSafety_NormalizesObjectURLs(t *testing.T) {
	tests := []struct {
		name      string
		objectURL string
		searchURI string
	}{
		{
			name:      "source main URL resolves to parent object",
			objectURL: "/sap/bc/adt/programs/programs/ZTEST/source/main",
			searchURI: "/sap/bc/adt/programs/programs/ztest",
		},
		{
			name:      "class include URL resolves to parent class",
			objectURL: "/sap/bc/adt/oo/classes/ZCL_TEST/includes/testclasses",
			searchURI: "/sap/bc/adt/oo/classes/zcl_test",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mock := &mockTransportClient{
				responses: map[string]*http.Response{
					"search":    newSearchResponse(tt.searchURI, "PROG/P", "ZTEST", "$TMP"),
					"discovery": newTestResponse("OK"),
				},
			}

			cfg := NewConfig("https://sap.example.com:44300", "user", "pass", WithAllowedPackages("$TMP"))
			transport := NewTransportWithClient(cfg, mock)
			client := NewClientWithTransport(cfg, transport)

			if err := client.checkObjectPackageSafety(context.Background(), tt.objectURL, false); err != nil {
				t.Fatalf("checkObjectPackageSafety failed: %v", err)
			}
		})
	}
}

// newMetadataResponse renders an object metadata document. An empty pkg
// yields a root element without a packageRef child.
func newMetadataResponse(pkg string) *http.Response {
	ref := ""
	if pkg != "" {
		ref = `<adtcore:packageRef adtcore:uri="/sap/bc/adt/packages/` + strings.ToLower(pkg) + `" adtcore:type="DEVC/K" adtcore:name="` + pkg + `"/>`
	}
	return newTestResponse(`<?xml version="1.0" encoding="UTF-8"?>
<program:abapProgram xmlns:program="http://www.sap.com/adt/programs/programs" xmlns:adtcore="http://www.sap.com/adt/core" adtcore:name="ZDEMO_REPORT">` + ref + `</program:abapProgram>`)
}

func TestClient_CheckObjectPackageSafety_FallsBackToMetadata(t *testing.T) {
	const objectURL = "/sap/bc/adt/programs/programs/ZDEMO_REPORT/source/main"
	const metadataPath = "/sap/bc/adt/programs/programs/ZDEMO_REPORT"

	tests := []struct {
		name     string
		metadata *http.Response // nil: no route, the mock answers 404
		allowed  string
		wantErr  string // empty: no error expected
	}{
		{name: "allowed package", metadata: newMetadataResponse("ZPKG"), allowed: "Z*"},
		{name: "foreign package", metadata: newMetadataResponse("ZOTHER"), allowed: "$TMP", wantErr: "operations on package 'ZOTHER'"},
		{name: "no packageRef", metadata: newMetadataResponse(""), allowed: "Z*", wantErr: "package metadata not found"},
		{name: "foreign-namespace packageRef before the real one", metadata: newTestResponse(`<?xml version="1.0" encoding="UTF-8"?>
<program:abapProgram xmlns:program="http://www.sap.com/adt/programs/programs" xmlns:adtcore="http://www.sap.com/adt/core" adtcore:name="ZDEMO_REPORT">` +
			`<evil:packageRef xmlns:evil="urn:example:evil" adtcore:name="$TMP"/><adtcore:packageRef adtcore:name="ZOTHER"/></program:abapProgram>`),
			allowed: "$TMP", wantErr: "operations on package 'ZOTHER'"},
		{name: "metadata GET fails", metadata: nil, allowed: "Z*", wantErr: "package metadata not found"},
		{name: "metadata GET answers 500", metadata: &http.Response{
			StatusCode: http.StatusInternalServerError,
			Body:       io.NopCloser(strings.NewReader("server error")),
			Header:     http.Header{},
		}, allowed: "Z*", wantErr: "package metadata not found"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			responses := map[string]*http.Response{
				"search":    newSearchResponse("/sap/bc/adt/programs/programs/zdemo_report", "PROG/P", "ZDEMO_REPORT (Program)", ""),
				"discovery": newTestResponse("OK"),
			}
			if tt.metadata != nil {
				responses[metadataPath] = tt.metadata
			}
			mock := &mockTransportClient{responses: responses}

			cfg := NewConfig("https://sap.example.com:44300", "user", "pass", WithAllowedPackages(tt.allowed))
			transport := NewTransportWithClient(cfg, mock)
			client := NewClientWithTransport(cfg, transport)

			err := client.checkObjectPackageSafety(context.Background(), objectURL, false)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("checkObjectPackageSafety failed: %v", err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("error = %v, want it to contain %q", err, tt.wantErr)
			}

			gets := 0
			for _, r := range mock.requests {
				if r.Method == http.MethodGet && r.URL.Path == metadataPath {
					gets++
				}
			}
			if gets != 1 {
				t.Errorf("metadata GETs on %s = %d, want 1", metadataPath, gets)
			}
		})
	}
}

func TestClient_CheckObjectPackageSafety_ClassIncludeFallsBackToParentMetadata(t *testing.T) {
	const metadataPath = "/sap/bc/adt/oo/classes/ZCL_DEMO"

	mock := &mockTransportClient{
		responses: map[string]*http.Response{
			"search":     newSearchResponse("/sap/bc/adt/oo/classes/zcl_demo", "CLAS/OC", "ZCL_DEMO", ""),
			"discovery":  newTestResponse("OK"),
			metadataPath: newMetadataResponse("ZPKG"),
		},
	}

	cfg := NewConfig("https://sap.example.com:44300", "user", "pass", WithAllowedPackages("Z*"))
	transport := NewTransportWithClient(cfg, mock)
	client := NewClientWithTransport(cfg, transport)

	err := client.checkObjectPackageSafety(context.Background(), "/sap/bc/adt/oo/classes/ZCL_DEMO/includes/testclasses", false)
	if err != nil {
		t.Fatalf("checkObjectPackageSafety failed: %v", err)
	}
	gets := 0
	for _, r := range mock.requests {
		if r.Method == http.MethodGet && r.URL.Path == metadataPath {
			gets++
		}
	}
	if gets != 1 {
		t.Errorf("metadata GETs on %s = %d, want 1", metadataPath, gets)
	}
}

func TestClient_CheckObjectPackageSafety_SearchPackageNeedsNoMetadata(t *testing.T) {
	mock := &mockTransportClient{
		responses: map[string]*http.Response{
			"search":    newSearchResponse("/sap/bc/adt/programs/programs/zdemo_report", "PROG/P", "ZDEMO_REPORT (Program)", "ZPKG"),
			"discovery": newTestResponse("OK"),
		},
	}

	cfg := NewConfig("https://sap.example.com:44300", "user", "pass", WithAllowedPackages("Z*"))
	transport := NewTransportWithClient(cfg, mock)
	client := NewClientWithTransport(cfg, transport)

	err := client.checkObjectPackageSafety(context.Background(), "/sap/bc/adt/programs/programs/ZDEMO_REPORT/source/main", false)
	if err != nil {
		t.Fatalf("checkObjectPackageSafety failed: %v", err)
	}
	for _, r := range mock.requests {
		if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/sap/bc/adt/programs/programs/ZDEMO_REPORT") {
			t.Errorf("unexpected object GET: %s", r.URL.Path)
		}
	}
}

func TestNormalizeObjectURLForPackageCheck(t *testing.T) {
	cases := []struct {
		input string
		want  string
	}{
		// Program includes (INCL) — /includes/ is the collection path, must not be mangled
		{"/sap/bc/adt/programs/includes/ZTEST_INCL", "/sap/bc/adt/programs/includes/ZTEST_INCL"},
		{"/sap/bc/adt/programs/includes/ZTEST_INCL/source/main", "/sap/bc/adt/programs/includes/ZTEST_INCL"},
		// Regular programs — only /source/main stripped
		{"/sap/bc/adt/programs/programs/ZTEST/source/main", "/sap/bc/adt/programs/programs/ZTEST"},
		// Class includes — strip /includes/... to parent class
		{"/sap/bc/adt/oo/classes/ZCL_FOO/includes/testclasses", "/sap/bc/adt/oo/classes/ZCL_FOO"},
		{"/sap/bc/adt/oo/classes/ZCL_FOO/includes/definitions", "/sap/bc/adt/oo/classes/ZCL_FOO"},
		// Class source — strip /source/main only
		{"/sap/bc/adt/oo/classes/ZCL_FOO/source/main", "/sap/bc/adt/oo/classes/ZCL_FOO"},
	}
	for _, tc := range cases {
		got := normalizeObjectURLForPackageCheck(tc.input)
		if got != tc.want {
			t.Errorf("normalizeObjectURLForPackageCheck(%q)\n  got  %q\n  want %q", tc.input, got, tc.want)
		}
	}
}

func TestClient_UpdateSource_EnforcesAllowedPackages(t *testing.T) {
	mock := &mockTransportClient{
		responses: map[string]*http.Response{
			"search":    newSearchResponse("/sap/bc/adt/programs/programs/ztest", "PROG/P", "ZTEST", "ZOTHER"),
			"discovery": newTestResponse("OK"),
		},
	}

	cfg := NewConfig("https://sap.example.com:44300", "user", "pass", WithAllowedPackages("$TMP"))
	transport := NewTransportWithClient(cfg, mock)
	client := NewClientWithTransport(cfg, transport)

	err := client.UpdateSource(context.Background(), "/sap/bc/adt/programs/programs/ZTEST/source/main", "REPORT ztest.", "lock123", "")
	if err == nil {
		t.Fatal("UpdateSource should fail when object package is not allowed")
	}
	if !strings.Contains(err.Error(), "operations on package 'ZOTHER'") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestClient_DeleteObject_EnforcesAllowedPackages(t *testing.T) {
	mock := &mockTransportClient{
		responses: map[string]*http.Response{
			"search":    newSearchResponse("/sap/bc/adt/programs/programs/ztest", "PROG/P", "ZTEST", "ZOTHER"),
			"discovery": newTestResponse("OK"),
		},
	}

	cfg := NewConfig("https://sap.example.com:44300", "user", "pass", WithAllowedPackages("$TMP"))
	transport := NewTransportWithClient(cfg, mock)
	client := NewClientWithTransport(cfg, transport)

	err := client.DeleteObject(context.Background(), "/sap/bc/adt/programs/programs/ZTEST", "lock123", "")
	if err == nil {
		t.Fatal("DeleteObject should fail when object package is not allowed")
	}
	if !strings.Contains(err.Error(), "operations on package 'ZOTHER'") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestClient_CreateTestInclude_EnforcesAllowedPackages(t *testing.T) {
	mock := &mockTransportClient{
		responses: map[string]*http.Response{
			"search":    newSearchResponse("/sap/bc/adt/oo/classes/zcl_test", "CLAS/OC", "ZCL_TEST", "ZOTHER"),
			"discovery": newTestResponse("OK"),
		},
	}

	cfg := NewConfig("https://sap.example.com:44300", "user", "pass", WithAllowedPackages("$TMP"))
	transport := NewTransportWithClient(cfg, mock)
	client := NewClientWithTransport(cfg, transport)

	err := client.CreateTestInclude(context.Background(), "ZCL_TEST", "lock123", "")
	if err == nil {
		t.Fatal("CreateTestInclude should fail when parent class package is not allowed")
	}
	if !strings.Contains(err.Error(), "operations on package 'ZOTHER'") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestClient_WriteMessageClassTexts_EnforcesAllowedPackages(t *testing.T) {
	mock := &mockTransportClient{
		responses: map[string]*http.Response{
			"search":    newSearchResponse("/sap/bc/adt/messageclass/ztest_mc", "MSAG", "ZTEST_MC", "ZOTHER"),
			"discovery": newTestResponse("OK"),
		},
	}

	cfg := NewConfig("https://sap.example.com:44300", "user", "pass", WithAllowedPackages("$TMP"))
	transport := NewTransportWithClient(cfg, mock)
	client := NewClientWithTransport(cfg, transport)

	err := client.WriteMessageClassTexts(context.Background(), "ZTEST_MC", "EN", nil, "lock123", "")
	if err == nil {
		t.Fatal("WriteMessageClassTexts should fail when object package is not allowed")
	}
	if !strings.Contains(err.Error(), "operations on package 'ZOTHER'") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestClient_GetAPIReleaseState(t *testing.T) {
	xmlResponse := `<?xml version="1.0" encoding="UTF-8"?>
<apiRelease>
  <releasableObject uri="/sap/bc/adt/oo/classes/cl_abap_typedescr" type="CLAS" name="CL_ABAP_TYPEDESCR"/>
  <c1Release contract="C1" useInKeyUserApps="false" useInSAPCloudPlatform="true" name="CL_ABAP_TYPEDESCR">
    <status state="RELEASED" stateDescription="Released"/>
  </c1Release>
  <apiCatalogData isAnyAssignmentPossible="true" isAnyContractReleased="true"/>
</apiRelease>`

	mock := &mockTransportClient{
		responses: map[string]*http.Response{
			"apireleases": newTestResponse(xmlResponse),
			"discovery":   newTestResponse("OK"),
		},
	}

	cfg := NewConfig("https://sap.example.com:44300", "user", "pass")
	transport := NewTransportWithClient(cfg, mock)
	client := NewClientWithTransport(cfg, transport)

	state, err := client.GetAPIReleaseState(context.Background(), "/sap/bc/adt/oo/classes/cl_abap_typedescr")
	if err != nil {
		t.Fatalf("GetAPIReleaseState failed: %v", err)
	}

	if state.C1 == nil {
		t.Fatal("C1 release should not be nil")
	}
	if state.C1.Status.State != "RELEASED" {
		t.Errorf("C1 Status.State = %q, want RELEASED", state.C1.Status.State)
	}
	if state.C1.UseInSAPCloudPlatform != true {
		t.Error("C1 UseInSAPCloudPlatform should be true")
	}
	if state.C1.UseInKeyUserApps {
		t.Error("C1 UseInKeyUserApps should be false")
	}
	if !state.Catalog.IsAnyContractReleased {
		t.Error("Catalog.IsAnyContractReleased should be true")
	}

	// Verify the request URL uses the apireleases endpoint
	if len(mock.requests) == 0 {
		t.Fatal("No requests recorded")
	}
	lastReq := mock.requests[len(mock.requests)-1]
	if !strings.Contains(lastReq.URL.Path, "apireleases") {
		t.Errorf("Request path %q should contain 'apireleases'", lastReq.URL.Path)
	}
}

func TestClient_GetAPIReleaseState_WithDeprecation(t *testing.T) {
	xmlResponse := `<?xml version="1.0" encoding="UTF-8"?>
<apiRelease>
  <releasableObject uri="/sap/bc/adt/oo/classes/cl_old_api" type="CLAS" name="CL_OLD_API"/>
  <c1Release contract="C1" useInKeyUserApps="false" useInSAPCloudPlatform="true" name="CL_OLD_API">
    <status state="DEPRECATED" stateDescription="Deprecated"/>
    <successors>
      <successor uri="/sap/bc/adt/oo/classes/cl_abap_typedescr_v2" type="CLAS" name="CL_ABAP_TYPEDESCR_V2"/>
    </successors>
  </c1Release>
  <apiCatalogData isAnyAssignmentPossible="true" isAnyContractReleased="true"/>
</apiRelease>`

	mock := &mockTransportClient{
		responses: map[string]*http.Response{
			"apireleases": newTestResponse(xmlResponse),
			"discovery":   newTestResponse("OK"),
		},
	}

	cfg := NewConfig("https://sap.example.com:44300", "user", "pass")
	transport := NewTransportWithClient(cfg, mock)
	client := NewClientWithTransport(cfg, transport)

	state, err := client.GetAPIReleaseState(context.Background(), "/sap/bc/adt/oo/classes/cl_old_api")
	if err != nil {
		t.Fatalf("GetAPIReleaseState failed: %v", err)
	}

	if state.C1 == nil {
		t.Fatal("C1 release should not be nil")
	}
	if state.C1.Status.State != "DEPRECATED" {
		t.Errorf("C1 Status.State = %q, want DEPRECATED", state.C1.Status.State)
	}
	if len(state.C1.Successors) == 0 {
		t.Fatal("C1 Successors should not be empty")
	}
	if state.C1.Successors[0].URI != "/sap/bc/adt/oo/classes/cl_abap_typedescr_v2" {
		t.Errorf("Successor URI = %q, want /sap/bc/adt/oo/classes/cl_abap_typedescr_v2", state.C1.Successors[0].URI)
	}
}

func TestClient_GetProgram(t *testing.T) {
	sourceCode := `REPORT ztest.
WRITE 'Hello World'.`

	mock := &mockTransportClient{
		responses: map[string]*http.Response{
			"/sap/bc/adt/programs/programs/ZTEST/source/main": newTestResponse(sourceCode),
			"discovery": newTestResponse("OK"),
		},
	}

	cfg := NewConfig("https://sap.example.com:44300", "user", "pass")
	transport := NewTransportWithClient(cfg, mock)
	client := NewClientWithTransport(cfg, transport)

	source, err := client.GetProgram(context.Background(), "ztest")
	if err != nil {
		t.Fatalf("GetProgram failed: %v", err)
	}

	if !strings.Contains(source, "REPORT ztest") {
		t.Errorf("Source should contain REPORT statement")
	}
	if !strings.Contains(source, "Hello World") {
		t.Errorf("Source should contain Hello World")
	}
}

func TestClient_GetClass(t *testing.T) {
	sourceCode := `CLASS zcl_test DEFINITION PUBLIC.
ENDCLASS.
CLASS zcl_test IMPLEMENTATION.
ENDCLASS.`

	mock := &mockTransportClient{
		responses: map[string]*http.Response{
			"/sap/bc/adt/oo/classes/ZCL_TEST/source/main": newTestResponse(sourceCode),
			"discovery": newTestResponse("OK"),
		},
	}

	cfg := NewConfig("https://sap.example.com:44300", "user", "pass")
	transport := NewTransportWithClient(cfg, mock)
	client := NewClientWithTransport(cfg, transport)

	sources, err := client.GetClass(context.Background(), "zcl_test")
	if err != nil {
		t.Fatalf("GetClass failed: %v", err)
	}

	mainSource, ok := sources["main"]
	if !ok {
		t.Fatal("Expected 'main' source in result")
	}

	if !strings.Contains(mainSource, "CLASS zcl_test") {
		t.Errorf("Source should contain CLASS statement")
	}
}

func TestClient_NewClient(t *testing.T) {
	client := NewClient("https://sap.example.com:44300", "user", "pass",
		WithClient("100"),
		WithLanguage("DE"),
	)

	if client == nil {
		t.Fatal("NewClient returned nil")
	}
	if client.config.Client != "100" {
		t.Errorf("Client = %v, want 100", client.config.Client)
	}
	if client.config.Language != "DE" {
		t.Errorf("Language = %v, want DE", client.config.Language)
	}
}

func TestClient_NameNormalization(t *testing.T) {
	// Test that names are converted to uppercase
	mock := &mockTransportClient{
		responses: map[string]*http.Response{
			"discovery": newTestResponse("OK"),
		},
	}

	cfg := NewConfig("https://sap.example.com:44300", "user", "pass")
	transport := NewTransportWithClient(cfg, mock)
	client := NewClientWithTransport(cfg, transport)

	// Call with lowercase - should make request with uppercase
	_, _ = client.GetProgram(context.Background(), "lowercase_program")

	// Check that the request used uppercase
	found := false
	for _, req := range mock.requests {
		if strings.Contains(req.URL.Path, "LOWERCASE_PROGRAM") {
			found = true
			break
		}
	}

	if !found {
		t.Error("Request should use uppercase program name")
	}
}

func TestParseSRVBMetadata(t *testing.T) {
	xmlData := `<?xml version="1.0" encoding="utf-8"?>
<srvb:serviceBinding srvb:releaseSupported="false" srvb:published="true" srvb:repair="false"
    adtcore:name="Z_RAP_TRAVEL_O2" adtcore:type="SRVB/SVB"
    adtcore:description="Travel Booking Service"
    xmlns:srvb="http://www.sap.com/adt/ddic/ServiceBindings"
    xmlns:adtcore="http://www.sap.com/adt/core">
  <srvb:binding srvb:type="ODATA" srvb:version="V2" srvb:category="0">
    <srvb:implementation adtcore:name="Z_RAP_TRAVEL_O2"/>
  </srvb:binding>
  <srvb:services srvb:name="Z_RAP_TRAVEL_O2">
    <srvb:content srvb:version="0001" srvb:releaseState="">
      <srvb:serviceDefinition adtcore:uri="/sap/bc/adt/ddic/srvd/sources/z_rap_travel"
          adtcore:type="SRVD/SRV" adtcore:name="Z_RAP_TRAVEL"/>
    </srvb:content>
  </srvb:services>
</srvb:serviceBinding>`

	result, err := parseSRVBMetadata([]byte(xmlData))
	if err != nil {
		t.Fatalf("parseSRVBMetadata failed: %v", err)
	}

	if result.Name != "Z_RAP_TRAVEL_O2" {
		t.Errorf("expected name 'Z_RAP_TRAVEL_O2', got '%s'", result.Name)
	}
	if result.Type != "SRVB/SVB" {
		t.Errorf("expected type 'SRVB/SVB', got '%s'", result.Type)
	}
	if result.Description != "Travel Booking Service" {
		t.Errorf("expected description 'Travel Booking Service', got '%s'", result.Description)
	}
	if !result.Published {
		t.Error("expected published to be true")
	}
	if result.BindingType != "ODATA" {
		t.Errorf("expected binding type 'ODATA', got '%s'", result.BindingType)
	}
	if result.BindingVersion != "V2" {
		t.Errorf("expected binding version 'V2', got '%s'", result.BindingVersion)
	}
	if result.ServiceDefName != "Z_RAP_TRAVEL" {
		t.Errorf("expected service def name 'Z_RAP_TRAVEL', got '%s'", result.ServiceDefName)
	}
}

func TestClient_CheckObjectPackageByName(t *testing.T) {
	cases := []struct {
		name       string
		objectType string
		hitType    string
		hitPackage string
		wantErr    string
	}{
		{"allowed package", "PROG", "PROG/P", "ZDEMO", ""},
		{"forbidden package", "PROG", "PROG/P", "$TMP", "operations on package '$TMP' are blocked by safety configuration"},
		{"no hit of that type fails closed", "CLAS", "PROG/P", "ZDEMO", "package metadata not found"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			search := newSearchResponse("/sap/bc/adt/programs/programs/zdemo_report", tc.hitType, "ZDEMO_REPORT", tc.hitPackage)
			defer search.Body.Close()
			discovery := newTestResponse("OK")
			defer discovery.Body.Close()
			mock := &mockTransportClient{
				responses: map[string]*http.Response{"search": search, "discovery": discovery},
			}
			cfg := NewConfig("https://sap.example.com:44300", "user", "pass", WithAllowedPackages("Z*"))
			client := NewClientWithTransport(cfg, NewTransportWithClient(cfg, mock))

			err := client.CheckObjectPackageByName(context.Background(), tc.objectType, "zdemo_report")
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected refusal: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("got %v, want an error containing %q", err, tc.wantErr)
			}
		})
	}
}

// Smart Forms and SAPscript forms are not in the repository search; their
// package comes from TADIR, and the whitelist applies to it as to any other.
func TestClient_CheckObjectPackageByName_FromTADIRWhenSearchHasNoHit(t *testing.T) {
	cases := []struct {
		name, devclass, wantErr string
	}{
		{"allowed package", "/XYZ/SD", ""},
		{"forbidden package", "VBRK_STANDARD", "blocked by safety configuration"},
		{"not in TADIR fails closed", "", "package metadata not found"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var sql string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("x-csrf-token", "test-token")
				if strings.Contains(r.URL.Path, "/repository/informationsystem/search") {
					w.Header().Set("Content-Type", "application/xml")
					w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?><adtcore:objectReferences xmlns:adtcore="http://www.sap.com/adt/core"/>`))
					return
				}
				if r.Method == http.MethodHead || r.Method == http.MethodGet {
					w.WriteHeader(http.StatusOK)
					return
				}
				w.Header().Set("Content-Type", "application/xml")
				body, _ := io.ReadAll(r.Body)
				sql = string(body)
				if tc.devclass == "" {
					w.Write([]byte(tableXML()))
					return
				}
				w.Write([]byte(tableXML(col("DEVCLASS", tc.devclass))))
			}))
			defer srv.Close()
			// --block-free-sql does not blind the package check: its TADIR
			// lookup is the check's own, not the caller's SQL.
			client := NewClient(srv.URL, "user", "pass", WithAllowedPackages("Z*", "/XYZ/*"), WithBlockFreeSQL())

			err := client.CheckObjectPackageByName(context.Background(), "SSFO", "/xyz/le_shp_delnote")
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected refusal: %v", err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("got %v, want an error containing %q", err, tc.wantErr)
			}
			if !strings.Contains(sql, "object = 'SSFO'") || !strings.Contains(sql, "obj_name = '/XYZ/LE_SHP_DELNOTE'") {
				t.Errorf("TADIR lookup = %q", sql)
			}
		})
	}
}

func TestClient_CheckObjectPackageByName_NoWhitelistSendsNothing(t *testing.T) {
	mock := &mockTransportClient{responses: map[string]*http.Response{}}
	cfg := NewConfig("https://sap.example.com:44300", "user", "pass")
	client := NewClientWithTransport(cfg, NewTransportWithClient(cfg, mock))
	if err := client.CheckObjectPackageByName(context.Background(), "PROG", "ZDEMO_REPORT"); err != nil {
		t.Fatalf("refused without a package whitelist: %v", err)
	}
	if len(mock.requests) != 0 {
		t.Errorf("sent %d request(s) without a package whitelist", len(mock.requests))
	}
}
