package main

import "testing"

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
