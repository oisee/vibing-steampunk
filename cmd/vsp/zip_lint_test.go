package main

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// lintDemoZip is an abapGit offline zip with one good class and one program
// with a garbage statement (unbalanced parentheses) on row 2.
func lintDemoZip(t *testing.T) (path string, data []byte) {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for _, e := range []struct{ name, content string }{
		{".abapgit.xml", `<?xml version="1.0" encoding="utf-8"?><asx:abap xmlns:asx="http://www.sap.com/abapxml" version="1.0"><asx:values><DATA>` +
			`<STARTING_FOLDER>/src/</STARTING_FOLDER><FOLDER_LOGIC>PREFIX</FOLDER_LOGIC></DATA></asx:values></asx:abap>`},
		{"src/zcl_demo_good.clas.abap", "CLASS zcl_demo_good DEFINITION PUBLIC.\n  PUBLIC SECTION.\n    METHODS run.\nENDCLASS.\n" +
			"CLASS zcl_demo_good IMPLEMENTATION.\n  METHOD run.\n    cl_demo=>show( |{ lines( VALUE string_table( ) ) }| ).\n  ENDMETHOD.\nENDCLASS.\n"},
		{"src/zdemo_bad.prog.abap", "REPORT zdemo_bad.\nWRITE ( 'garbage'.\n"},
	} {
		f, err := w.Create(e.name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.Write([]byte(e.content))
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	path = filepath.Join(t.TempDir(), "lint-demo.zip")
	if err := os.WriteFile(path, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return path, b.Bytes()
}

func TestZipLintReport(t *testing.T) {
	_, data := lintDemoZip(t)
	srcs, err := zipABAPSources(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(srcs) != 2 {
		t.Fatalf("sources %d, want 2", len(srcs))
	}
	r := lintSources(srcs)
	if r.Files != 2 || r.FilesWith != 1 || len(r.Problems) != 1 {
		t.Fatalf("report %+v", r)
	}
	want := "lint: 1 statements not parsed in 1 files (first: src/zdemo_bad.prog.abap:2 unbalanced parentheses: WRITE ( 'garbage' .)"
	if got := r.Summary(); got != want {
		t.Errorf("summary\n got %q\nwant %q", got, want)
	}
	if got := lintSources(srcs[:1]).Summary(); !strings.Contains(got, "none unparsed") {
		t.Errorf("clean summary %q", got)
	}
}

// The lint pass of import-zip is local and comes before the first request:
// advisory by default (the import goes on to the system), refusing with
// --lint-strict before anything is sent, left out with --skip-lint.
func TestGitImportZipLintPass(t *testing.T) {
	cases := []struct {
		name          string
		flags         map[string]string
		wantOut       string
		wantLintErr   bool
		wantContacted bool
	}{
		{"advisory", nil, "lint: 1 statements not parsed in 1 files (first: src/zdemo_bad.prog.abap:2", false, true},
		{"strict", map[string]string{"lint-strict": "true"}, "lint: 1 statements not parsed", true, false},
		{"skipped", map[string]string{"lint-strict": "true", "skip-lint": "true"}, "lint: skipped (--skip-lint)", false, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			hits, _, _ := uploadCLIEnv(t, "")
			restoreCommandFlags(t)
			zipPath, _ := lintDemoZip(t)
			flags := map[string]string{"package": "$ZDEMO", "wait": "0"}
			for k, v := range c.flags {
				flags[k] = v
			}
			for k, v := range flags {
				if err := gitImportZipCmd.Flags().Set(k, v); err != nil {
					t.Fatal(err)
				}
			}
			var err error
			out := captureStderr(t, func() { err = gitImportZipCmd.RunE(gitImportZipCmd, []string{zipPath}) })
			if !strings.Contains(out, c.wantOut) {
				t.Errorf("stderr %q, want %q", out, c.wantOut)
			}
			// The fake system refuses everything: past the lint, the import
			// fails at the system, never on the lint.
			if err == nil {
				t.Fatal("the fake system refuses: want an error")
			}
			if isLint := strings.HasPrefix(err.Error(), "lint:"); isLint != c.wantLintErr {
				t.Errorf("error %v: lint refusal %v, want %v", err, isLint, c.wantLintErr)
			}
			if n := hits(); (n > 0) != c.wantContacted {
				t.Errorf("%d requests reached the system, want contacted=%v", n, c.wantContacted)
			}
		})
	}
}

// install abapgit shows the lint pass in its plan, also in --dry-run and
// without a system; the embedded abapGit parses clean.
func TestInstallAbapGitDryRunShowsLint(t *testing.T) {
	var err error
	out := captureStderr(t, func() {
		_, err = runEnvOnlyCLI(t, nil, "install", "abapgit", "--edition", "dev", "--dry-run", "--lint-strict")
	})
	if err != nil {
		t.Fatalf("dry run: %v", err)
	}
	lint := strings.Index(out, "lint: ")
	dry := strings.Index(out, "Dry run - no changes made.")
	if lint < 0 || dry < lint || !strings.Contains(out[lint:], "none unparsed") {
		t.Errorf("plan output has no clean lint line before the dry-run end:\n%s", out)
	}
}
