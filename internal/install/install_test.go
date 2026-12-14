package install

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/oisee/vibing-steampunk/pkg/adt"
)

type fakeClient struct {
	packageProbes []packageProbe
	probeIndex    int
	createErr     error
	createCalls   int
	createOpts    adt.CreateObjectOptions
	writeResult   *adt.WriteSourceResult
	writeErr      error
	writeOpts     *adt.WriteSourceOptions
	readBack      string
	readBackErr   error
}

type packageProbe struct {
	exists bool
	err    error
}

func (f *fakeClient) PackageExists(context.Context, string) (bool, error) {
	if f.probeIndex >= len(f.packageProbes) {
		return false, errors.New("unexpected package probe")
	}
	probe := f.packageProbes[f.probeIndex]
	f.probeIndex++
	return probe.exists, probe.err
}

func (f *fakeClient) CreateObject(_ context.Context, opts adt.CreateObjectOptions) error {
	f.createCalls++
	f.createOpts = opts
	return f.createErr
}

func (f *fakeClient) WriteSource(_ context.Context, _, _, _ string, opts *adt.WriteSourceOptions) (*adt.WriteSourceResult, error) {
	f.writeOpts = opts
	return f.writeResult, f.writeErr
}

func (f *fakeClient) GetSource(context.Context, string, string, *adt.GetSourceOptions) (string, error) {
	return f.readBack, f.readBackErr
}

func TestEnsurePackage(t *testing.T) {
	tests := []struct {
		name        string
		fake        *fakeClient
		wantCreated bool
		wantErr     bool
		wantCreates int
	}{
		{name: "existing", fake: &fakeClient{packageProbes: []packageProbe{{exists: true}}}},
		{name: "created and verified", fake: &fakeClient{packageProbes: []packageProbe{{}, {exists: true}}}, wantCreated: true, wantCreates: 1},
		{name: "concurrent create verified", fake: &fakeClient{packageProbes: []packageProbe{{}, {exists: true}}, createErr: errors.New("already exists")}, wantCreates: 1},
		{name: "initial probe inconclusive", fake: &fakeClient{packageProbes: []packageProbe{{err: errors.New("synthetic auth failure")}}}, wantErr: true},
		{name: "success but absent", fake: &fakeClient{packageProbes: []packageProbe{{}, {}}}, wantErr: true, wantCreates: 1},
		{name: "create failed and absent", fake: &fakeClient{packageProbes: []packageProbe{{}, {}}, createErr: errors.New("synthetic create failure")}, wantErr: true, wantCreates: 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			created, err := EnsurePackage(context.Background(), tt.fake, "$SYNTHETIC", "Synthetic package")
			if (err != nil) != tt.wantErr {
				t.Fatalf("error = %v, wantErr=%t", err, tt.wantErr)
			}
			if created != tt.wantCreated {
				t.Fatalf("created = %t, want %t", created, tt.wantCreated)
			}
			if tt.fake.createCalls != tt.wantCreates {
				t.Fatalf("create calls = %d, want %d", tt.fake.createCalls, tt.wantCreates)
			}
		})
	}
}

func TestEnsurePackage_NoCreateResource(t *testing.T) {
	fake := &fakeClient{
		packageProbes: []packageProbe{{}, {}},
		createErr:     &adt.APIError{StatusCode: 404, Message: "No suitable resource found", Path: "/sap/bc/adt/packages"},
	}
	_, err := EnsurePackage(context.Background(), fake, "ZSYNTHETIC", "Synthetic package")
	if err == nil || !strings.Contains(err.Error(), "SE21") {
		t.Fatalf("error = %v, want the SE21 route", err)
	}
}

func TestDeploySource(t *testing.T) {
	tests := []struct {
		name    string
		fake    *fakeClient
		wantErr string
	}{
		{name: "verified", fake: &fakeClient{writeResult: &adt.WriteSourceResult{Success: true, Activation: &adt.ActivationResult{Success: true}}, readBack: "synthetic source"}},
		{name: "transport error", fake: &fakeClient{writeErr: errors.New("synthetic request failure")}, wantErr: "synthetic request failure"},
		{name: "nil result", fake: &fakeClient{}, wantErr: "no result"},
		{name: "logical failure", fake: &fakeClient{writeResult: &adt.WriteSourceResult{Message: "synthetic workflow failure"}}, wantErr: "synthetic workflow failure"},
		{name: "syntax failure", fake: &fakeClient{writeResult: &adt.WriteSourceResult{Success: true, SyntaxErrors: []adt.SyntaxCheckResult{{Severity: "E"}}}}, wantErr: "syntax error"},
		{name: "activation failure", fake: &fakeClient{writeResult: &adt.WriteSourceResult{Success: true, Activation: &adt.ActivationResult{Messages: []adt.ActivationResultMessage{{Type: "E", ShortText: "synthetic activation failure"}}}}}, wantErr: "activation failure"},
		{name: "read-back failure", fake: &fakeClient{writeResult: &adt.WriteSourceResult{Success: true}, readBackErr: errors.New("synthetic read failure")}, wantErr: "read-back failed"},
		{name: "empty read-back", fake: &fakeClient{writeResult: &adt.WriteSourceResult{Success: true}, readBack: "  "}, wantErr: "read-back was empty"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opts := &adt.WriteSourceOptions{Description: "Synthetic object"}
			_, err := DeploySource(context.Background(), tt.fake, "CLAS", "ZCL_SYNTHETIC", "synthetic source", opts)
			if tt.wantErr == "" && err != nil {
				t.Fatal(err)
			}
			if tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Fatalf("error = %v, want substring %q", err, tt.wantErr)
			}
			if tt.fake.writeOpts != opts {
				t.Fatal("write options were not forwarded")
			}
		})
	}
}

// vsp install printed "FAILED: WriteSource failed: Activation failed - check
// activation messages" and nothing else. The error DeploySource hands the CLI
// must carry SAP's messages.
func TestDeploySourceNamesTheActivationMessages(t *testing.T) {
	fake := &fakeClient{writeResult: &adt.WriteSourceResult{
		ObjectType: "PROG", ObjectName: "ZABAPGIT_STANDALONE",
		Message: "Activation failed - check activation messages",
		Activation: &adt.ActivationResult{Messages: []adt.ActivationResultMessage{{
			ObjDescr: "Program ZABAPGIT_STANDALONE", Type: "E", Line: 4711,
			ShortText: `The type "SXCO_AO_COMPONENT" is unknown.`,
		}}},
	}}
	_, err := DeploySource(context.Background(), fake, "PROG", "ZABAPGIT_STANDALONE", "REPORT zabapgit_standalone.", &adt.WriteSourceOptions{})
	if err == nil {
		t.Fatal("a refused activation must fail the deploy")
	}
	want := `[E] Program ZABAPGIT_STANDALONE, line 4711: The type "SXCO_AO_COMPONENT" is unknown.`
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("the install error must name SAP's message %q; got %q", want, err.Error())
	}
}

// A description longer than SAP's 60 characters is cut, not sent as it is:
// "vsp copy" named the package after the whole zip path and SAP refused it.
func TestEnsurePackageFitsTheDescription(t *testing.T) {
	fake := &fakeClient{packageProbes: []packageProbe{{}, {exists: true}}}
	long := "Deployed from /a/very/long/path/to/some/export/directory/package-export.zip"
	if _, err := EnsurePackage(context.Background(), fake, "$SYNTHETIC", long); err != nil {
		t.Fatal(err)
	}
	if got := fake.createOpts.Description; len([]rune(got)) > MaxDescription || got[:20] != long[:20] {
		t.Fatalf("description %q (%d chars)", got, len([]rune(got)))
	}
	if got := FitDescription("short"); got != "short" {
		t.Fatalf("a short description changed: %q", got)
	}
}
