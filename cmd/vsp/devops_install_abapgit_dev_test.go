package main

import (
	"strings"
	"testing"
)

func TestInjectorOutcome(t *testing.T) {
	cases := []struct {
		lines []string
		want  string
	}{
		{[]string{"INJECT payload ok: 10 bytes", "INJECT DONE errors=0 messages=12"}, ""},
		{[]string{"INJECT E CLAS ZCL_X broken", "INJECT DONE errors=1 messages=12"}, "abapGit reported errors: errors=1 messages=12"},
		{[]string{"INJECT ERROR payload damaged: 9 bytes, sha256 AB"}, "ERROR payload damaged: 9 bytes, sha256 AB"},
		{[]string{"INJECT payload ok: 10 bytes"}, "the injector wrote no result (no INJECT DONE in its spool)"},
		{nil, "the injector wrote no result (no INJECT DONE in its spool)"},
	}
	for _, c := range cases {
		if got := injectorOutcome(c.lines); got != c.want {
			t.Errorf("injectorOutcome(%q) = %q; want %q", c.lines, got, c.want)
		}
	}
}

func TestJobCountFromExecuteOutput(t *testing.T) {
	m := jobCountRe.FindStringSubmatch("JOBCOUNT=17585000")
	if m == nil || m[1] != "17585000" {
		t.Fatalf("got %v", m)
	}
	if jobCountRe.FindStringSubmatch("JOB_OPEN failed, sy-subrc 1") != nil {
		t.Error("a failure message read as a job count")
	}
}

// abapGit's import writes into the target package from inside the job, where
// the client's package guard never looks. With --allowed-packages set, a target
// or injector package outside the list is refused before the first request.
func TestInstallAbapGitDevRefusesPackagesOutsideAllowlist(t *testing.T) {
	cases := []struct {
		name, allowed string
		args          []string
		refusedRole   string
	}{
		{"target outside", "Z*,$TMP", nil, "target package"},
		{"injector outside", "$ZGIT_DEV", nil, "injector package"},
		{"explicit target outside", "$ZGIT_DEV,$TMP", []string{"--package", "$ZOTHER"}, "target package"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			args := append([]string{"install", "abapgit", "--edition", "dev"}, c.args...)
			requests, err := runEnvOnlyCLI(t, map[string]string{"SAP_ALLOWED_PACKAGES": c.allowed}, args...)
			if err == nil || !strings.Contains(err.Error(), c.refusedRole) || !strings.Contains(err.Error(), "blocked by safety configuration") {
				t.Fatalf("want a %s refusal, got %v", c.refusedRole, err)
			}
			if requests != 0 {
				t.Fatalf("%d requests reached SAP before the refusal", requests)
			}
		})
	}
}

// Control for the test above: with both packages allowed, the install gets
// past the check and talks to SAP (the fake refuses, so it still fails).
func TestInstallAbapGitDevAllowedPackagesReachSAP(t *testing.T) {
	requests, err := runEnvOnlyCLI(t, map[string]string{"SAP_ALLOWED_PACKAGES": "$ZGIT_DEV,$TMP"},
		"install", "abapgit", "--edition", "dev")
	if err != nil && strings.Contains(err.Error(), "blocked by safety configuration") {
		t.Fatalf("allowed packages refused: %v", err)
	}
	if requests == 0 {
		t.Fatalf("no request reached SAP; err=%v", err)
	}
}
