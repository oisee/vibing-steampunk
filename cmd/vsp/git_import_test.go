package main

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/oisee/vibing-steampunk/pkg/adt"
)

func writeCLIDemoZip(t *testing.T) string {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for n, c := range map[string]string{
		".abapgit.xml": `<?xml version="1.0" encoding="utf-8"?><asx:abap xmlns:asx="http://www.sap.com/abapxml" version="1.0"><asx:values><DATA>` +
			`<STARTING_FOLDER>/src/</STARTING_FOLDER><FOLDER_LOGIC>PREFIX</FOLDER_LOGIC></DATA></asx:values></asx:abap>`,
		"src/zdemo_report.prog.abap":  "REPORT zdemo_report.",
		"src/sub/zdemo_sub.prog.abap": "REPORT zdemo_sub.",
	} {
		f, _ := w.Create(n)
		_, _ = f.Write([]byte(c))
	}
	_ = w.Close()
	p := filepath.Join(t.TempDir(), "demo.zip")
	if err := os.WriteFile(p, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestGitAcceptDataLossFlagAndOutput(t *testing.T) {
	if err := gitImportZipCmd.Flags().Set("accept-data-loss", "TABL:ZDEMO_TABLE"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = gitImportZipCmd.Flags().Lookup("accept-data-loss").Value.(pflag.SliceValue).Replace(nil) })
	raw, _ := gitImportZipCmd.Flags().GetStringArray("accept-data-loss")
	got, err := parseGitAcceptDataLossFlags(raw)
	if err != nil || len(got) != 1 || got[0] != "TABL ZDEMO_TABLE" {
		t.Fatalf("flag: %v %v", got, err)
	}
	for _, value := range []string{"TABL:*", "PROG:ZDEMO_REPORT", "TABL:ZDEMO_TABLE:EXTRA", "TABL:ZDEMO_!"} {
		if _, err := parseGitAcceptDataLossFlags([]string{value}); err == nil {
			t.Errorf("accepted %q", value)
		}
	}
	f, err := os.CreateTemp(t.TempDir(), "status-*.txt")
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stderr
	os.Stderr = f
	printGitImportStatus(&adt.GitImportStatus{Result: &adt.GitImportResult{
		Outcome:          adt.GitImported,
		AcceptedDataLoss: []adt.GitAcceptedDataLoss{{ObjType: "TABL", ObjName: "ZDEMO_TABLE", Reason: "non-empty table, accepted by caller", HasRows: true}},
		IgnoredDataLoss:  []string{"TABL ZDEMO_OTHER"},
	}})
	os.Stderr = old
	_ = f.Close()
	data, err := os.ReadFile(f.Name())
	if err != nil || !strings.Contains(string(data), "accepted data loss: TABL ZDEMO_TABLE (non-empty table, accepted by caller)") || !strings.Contains(string(data), "ignored data-loss override: TABL ZDEMO_OTHER") {
		t.Errorf("output %q: %v", data, err)
	}

	// A refused import says "would accept", never "accepted".
	f, err = os.CreateTemp(t.TempDir(), "refused-*.txt")
	if err != nil {
		t.Fatal(err)
	}
	os.Stderr = f
	printGitImportStatus(&adt.GitImportStatus{Result: &adt.GitImportResult{
		Outcome: adt.GitRefused, Code: "DATA_LOSS",
		WouldAcceptDataLoss: []adt.GitAcceptedDataLoss{{ObjType: "TABL", ObjName: "ZDEMO_EMPTY", Reason: "empty table, accepted by caller"}},
	}})
	os.Stderr = old
	_ = f.Close()
	data, err = os.ReadFile(f.Name())
	if err != nil || !strings.Contains(string(data), "would accept data loss (import refused): TABL ZDEMO_EMPTY (empty table, accepted by caller)") || strings.Contains(string(data), "accepted data loss") {
		t.Errorf("refused output %q: %v", data, err)
	}
}

// Every refusal of vsp git import-zip and delete-objects comes before the
// system is contacted at all.
func TestGitCLI_RefusesBeforeContact(t *testing.T) {
	cases := map[string]struct {
		extra   string
		env     map[string]string
		pkg     string
		del     bool
		wantErr string
	}{
		"read_only system":                        {`,"read_only":true`, nil, "$ZDEMO", false, "read-only"},
		"SAP_READ_ONLY":                           {``, map[string]string{"SAP_READ_ONLY": "true"}, "$ZDEMO", false, "read-only"},
		"outside allowed":                         {`,"allowed_packages":["$ZOTHER"]`, nil, "$ZDEMO", false, "blocked"},
		"subpackage not allowed":                  {`,"allowed_packages":["$ZDEMO"]`, nil, "$ZDEMO", false, "$ZDEMO_SUB"},
		"transportable":                           {``, nil, "ZDEMO", false, "transportable"},
		"transportable, choice off, no transport": {`,"allow_transportable_edits":true`, map[string]string{"SAP_TRANSPORT_CHOICE": "off"}, "ZDEMO", false, "name the transport"},
		"delete read_only":                        {`,"read_only":true`, nil, "$ZDEMO", true, "read-only"},
		"delete outside allowed":                  {`,"allowed_packages":["$ZOTHER"]`, nil, "$ZDEMO", true, "blocked"},
		"delete transportable":                    {`,"allow_transportable_edits":true`, nil, "ZDEMO", true, "needs a transport"},
		"delete SAP_READ_ONLY":                    {``, map[string]string{"SAP_READ_ONLY": "true"}, "$ZDEMO", true, "read-only"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			hits, _, _ := uploadCLIEnv(t, c.extra)
			for k, v := range c.env {
				t.Setenv(k, v)
			}
			zipPath := writeCLIDemoZip(t)
			var err error
			if c.del {
				_ = gitDeleteObjectsCmd.Flags().Set("package", c.pkg)
				t.Cleanup(func() { _ = gitDeleteObjectsCmd.Flags().Set("package", "") })
				err = gitDeleteObjectsCmd.RunE(gitDeleteObjectsCmd, []string{"PROG ZDEMO_REPORT"})
			} else {
				_ = gitImportZipCmd.Flags().Set("package", c.pkg)
				t.Cleanup(func() { _ = gitImportZipCmd.Flags().Set("package", "") })
				err = gitImportZipCmd.RunE(gitImportZipCmd, []string{zipPath})
			}
			if err == nil || !strings.Contains(err.Error(), c.wantErr) {
				t.Errorf("got %v, want %q", err, c.wantErr)
			}
			if n := hits(); n != 0 {
				t.Errorf("the system was contacted %d times before the refusal", n)
			}
		})
	}
}

// Waiting that ends in a refusal, a lost connection or Ctrl-C fails with
// the job number; --wait running out is a pending result.
func TestGitWaitError(t *testing.T) {
	if err := gitWaitError("ZVSP_GIT_IMPORT", "12345678", nil, nil); err != nil {
		t.Errorf("no error: %v", err)
	}
	if err := gitWaitError("ZVSP_GIT_IMPORT", "12345678", context.DeadlineExceeded, nil); err != nil {
		t.Errorf("--wait ran out: %v", err)
	}
	for _, c := range []struct{ werr, parent error }{
		{context.Canceled, context.Canceled},
		{context.DeadlineExceeded, context.Canceled},
		{errors.New("git.import_status: NOT_YOUR_JOB: no"), nil},
		// The connection lost while waiting: a failure, not a timeout.
		{fmt.Errorf("the push channel failed while waiting for job ZVSP_GIT_IMPORT 12345678: %w", adt.ErrWebSocketClosed), nil},
		{errors.New("reading the state of job ZVSP_GIT_IMPORT 12345678: git.import_status: not connected"), nil},
	} {
		err := gitWaitError("ZVSP_GIT_IMPORT", "12345678", c.werr, c.parent)
		if err == nil || !strings.Contains(err.Error(), "12345678") || !errors.Is(err, c.werr) {
			t.Errorf("%v / %v: %v", c.werr, c.parent, err)
		}
	}
}

// delete-objects' old local --expect shadows the global identity pin: a
// pin-shaped value must still reach the pin, and a version value the
// version list.
func TestGitDeleteObjects_ExpectReachesTheIdentityPin(t *testing.T) {
	run := func(t *testing.T, args ...string) (error, func() int64) {
		t.Helper()
		hits, _, _ := uploadCLIEnv(t, "")
		restoreCommandFlags(t)
		withExpectFlag(t, "")
		t.Setenv("SAP_EXPECT", "")
		t.Cleanup(func() { rootCmd.SetArgs(nil); rootCmd.SetErr(nil) })
		rootCmd.SetErr(io.Discard)
		rootCmd.SetArgs(append([]string{"git", "delete-objects", "--package", "$ZDEMO_TMP"}, args...))
		return rootCmd.Execute(), hits
	}
	t.Run("pin reaches resolveSystemParams", func(t *testing.T) {
		_, _, _ = uploadCLIEnv(t, "")
		restoreCommandFlags(t)
		withExpectFlag(t, "")
		t.Setenv("SAP_EXPECT", "")
		if err := gitDeleteObjectsCmd.Flags().Set("expect", "SID.100/TESTUSER"); err != nil {
			t.Fatal(err)
		}
		versions, err := gitDeleteVersionExpects(gitDeleteObjectsCmd, io.Discard)
		if err != nil || len(versions) != 0 {
			t.Fatalf("versions %v, err %v", versions, err)
		}
		params, err := resolveSystemParams(gitDeleteObjectsCmd)
		if err != nil {
			t.Fatal(err)
		}
		if params.Expect != "SID.100/TESTUSER" || params.ExpectSource != "--expect" {
			t.Errorf("pin %q from %q, want SID.100/TESTUSER from --expect", params.Expect, params.ExpectSource)
		}
	})
	t.Run("wrong user is refused before contact", func(t *testing.T) {
		err, hits := run(t, "--expect", "SID.100/OTHERUSER", "PROG ZDEMO_REPORT")
		if !adt.IsIdentityMismatch(err) {
			t.Fatalf("want an identity refusal, got %v", err)
		}
		if n := hits(); n != 0 {
			t.Errorf("the system was contacted %d times", n)
		}
	})
	t.Run("malformed pin is an error, not a version", func(t *testing.T) {
		err, hits := run(t, "--expect", "SID.1/TESTUSER", "PROG ZDEMO_REPORT")
		if err == nil || !strings.Contains(err.Error(), "identity pin") {
			t.Fatalf("got %v", err)
		}
		if n := hits(); n != 0 {
			t.Errorf("the system was contacted %d times", n)
		}
	})
	t.Run("a pin with blanks around it is still the pin", func(t *testing.T) {
		restoreCommandFlags(t)
		withExpectFlag(t, "")
		_ = gitDeleteObjectsCmd.Flags().Set("expect", "SID.100/TESTUSER\n")
		versions, err := gitDeleteVersionExpects(gitDeleteObjectsCmd, io.Discard)
		if err != nil || len(versions) != 0 || expectFlag != "SID.100/TESTUSER" {
			t.Fatalf("versions %v, pin %q, err %v", versions, expectFlag, err)
		}
	})
	t.Run("a version separated by a line break is a version", func(t *testing.T) {
		restoreCommandFlags(t)
		withExpectFlag(t, "")
		_ = gitDeleteObjectsCmd.Flags().Set("expect", "CLAS\nZCL_DEMO_X\nsha256=abc")
		versions, err := gitDeleteVersionExpects(gitDeleteObjectsCmd, io.Discard)
		if err != nil || len(versions) != 1 || expectFlag != "" {
			t.Fatalf("versions %v, pin %q, err %v", versions, expectFlag, err)
		}
	})
	t.Run("old spelling of a version still works, with a warning", func(t *testing.T) {
		restoreCommandFlags(t)
		withExpectFlag(t, "")
		_ = gitDeleteObjectsCmd.Flags().Set("expect", "CLAS ZCL_DEMO_X sha256=abc")
		_ = gitDeleteObjectsCmd.Flags().Set("expect-version", "PROG ZDEMO_REPORT stamp=v2:x")
		var warn bytes.Buffer
		versions, err := gitDeleteVersionExpects(gitDeleteObjectsCmd, &warn)
		if err != nil || len(versions) != 2 || expectFlag != "" {
			t.Fatalf("versions %v, pin %q, err %v", versions, expectFlag, err)
		}
		if !strings.Contains(warn.String(), "deprecated") {
			t.Errorf("no deprecation warning: %q", warn.String())
		}
	})
}

// No subcommand's own flag may shadow a global persistent flag (the
// identity pin, the system, transportable edits, ...), except the
// deprecated delete-objects --expect, which hands pins back to the pin.
func TestNoSubcommandFlagShadowsAGlobalFlag(t *testing.T) {
	global := map[string]bool{}
	rootCmd.PersistentFlags().VisitAll(func(f *pflag.Flag) { global[f.Name] = true })
	for _, name := range []string{"expect", "system", "allow-transportable-edits"} {
		if !global[name] {
			t.Fatalf("global --%s is missing", name)
		}
	}
	var walk func(*cobra.Command)
	walk = func(c *cobra.Command) {
		for _, set := range []*pflag.FlagSet{c.LocalNonPersistentFlags(), c.PersistentFlags()} {
			set.VisitAll(func(f *pflag.Flag) {
				if c == rootCmd || !global[f.Name] {
					return
				}
				if c == gitDeleteObjectsCmd && f.Name == "expect" {
					return
				}
				t.Errorf("%s: --%s shadows the global --%s", c.CommandPath(), f.Name, f.Name)
			})
		}
		for _, sub := range c.Commands() {
			walk(sub)
		}
	}
	walk(rootCmd)
}

// delete-objects takes no objects only with --delete-repo.
func TestGitDeleteObjectsArgs(t *testing.T) {
	restoreCommandFlags(t)
	if err := gitDeleteObjectsCmd.Args(gitDeleteObjectsCmd, nil); err == nil {
		t.Error("no objects and no --delete-repo was accepted")
	}
	if err := gitDeleteObjectsCmd.Flags().Set("delete-repo", "true"); err != nil {
		t.Fatal(err)
	}
	if err := gitDeleteObjectsCmd.Args(gitDeleteObjectsCmd, nil); err != nil {
		t.Errorf("--delete-repo with no objects: %v", err)
	}
}
