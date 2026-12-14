package main

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/oisee/vibing-steampunk/embedded/deps"
	"github.com/oisee/vibing-steampunk/pkg/adt"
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
		{"injector outside", "$ZGIT_DEV*", nil, "injector package"},
		{"explicit target outside", "$ZGIT_DEV*,$TMP", []string{"--package", "$ZOTHER"}, "target package"},
		// abapGit's PREFIX folder logic puts src/ui into $ZGIT_DEV_UI: allowing
		// the target alone does not allow its subpackages.
		{"subpackages outside", "$ZGIT_DEV,$TMP", nil, "target package"},
		// abapGit's migration writes into $TMP whatever the injector package is.
		{"$TMP outside", "$ZGIT_DEV*,$ZINJ", []string{"--injector-package", "$ZINJ"}, "first-start objects go to $TMP"},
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
	requests, err := runEnvOnlyCLI(t, map[string]string{"SAP_ALLOWED_PACKAGES": "$ZGIT_DEV*,$TMP"},
		"install", "abapgit", "--edition", "dev")
	if err != nil && strings.Contains(err.Error(), "blocked by safety configuration") {
		t.Fatalf("allowed packages refused: %v", err)
	}
	if requests == 0 {
		t.Fatalf("no request reached SAP; err=%v", err)
	}
}

// A failed "is abapGit installed?" query is not read as "absent": the install
// stops there instead of writing the injector (the fake answers 503).
func TestInstallAbapGitDevStopsWhenTheInstalledCheckFails(t *testing.T) {
	for name, env := range map[string]map[string]string{
		"query fails":  {},
		"free SQL off": {"SAP_BLOCK_FREE_SQL": "true"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := runEnvOnlyCLI(t, env, "install", "abapgit", "--edition", "dev")
			if err == nil || !strings.Contains(err.Error(), "checking whether abapGit is installed") {
				t.Fatalf("want a stop at the installed check, got %v", err)
			}
		})
	}
}

// The developer version's zip passed to copy as a file is refused like
// `copy --embedded abapgit-full`, before anything reaches SAP: the embedded
// bytes, and the same files packed again (as abapGit's own download is).
func TestCopyRefusesTheAbapGitDeveloperZipAsAFile(t *testing.T) {
	for name, data := range map[string][]byte{
		"embedded bytes": deps.AbapGitFull,
		"repacked":       repackZip(t, deps.AbapGitFull),
	} {
		t.Run(name, func(t *testing.T) {
			if name == "repacked" && bytes.Equal(data, deps.AbapGitFull) {
				t.Fatal("repacking did not change the bytes")
			}
			file := filepath.Join(t.TempDir(), "renamed.zip")
			if err := os.WriteFile(file, data, 0o600); err != nil {
				t.Fatal(err)
			}
			requests, err := runEnvOnlyCLI(t, nil, "copy", file, "--to", "$ZDEMO")
			if err == nil || !strings.Contains(err.Error(), "install abapgit --edition dev") {
				t.Fatalf("want a refusal pointing at the installer, got %v", err)
			}
			if requests != 0 {
				t.Fatalf("%d requests reached SAP before the refusal", requests)
			}
		})
	}
}

// repackZip writes the files of data into a new zip, stored uncompressed.
func repackZip(t *testing.T, data []byte) []byte {
	t.Helper()
	r, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range r.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		w, err := zw.CreateHeader(&zip.FileHeader{Name: f.Name, Method: zip.Store})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.Copy(w, rc); err != nil {
			t.Fatal(err)
		}
		_ = rc.Close()
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// After a successful install the injector's programs are deleted, the
// payload parts first and the runnable injector last.
func TestRemoveInjectorDeletesEveryProgram(t *testing.T) {
	var mu sync.Mutex
	var deleted []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-CSRF-Token", "TOKEN")
		switch {
		case r.URL.Query().Get("_action") == "LOCK":
			w.Header().Set("Content-Type", "application/vnd.sap.as+xml")
			_, _ = io.WriteString(w, `<?xml version="1.0" encoding="UTF-8"?><asx:abap xmlns:asx="http://www.sap.com/abapxml"><asx:values><DATA><LOCK_HANDLE>HANDLE-1</LOCK_HANDLE><IS_LOCAL>X</IS_LOCAL></DATA></asx:values></asx:abap>`)
		case r.Method == http.MethodDelete:
			mu.Lock()
			deleted = append(deleted, strings.ToLower(r.URL.Path))
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer srv.Close()

	standalone, err := deps.StandaloneSource()
	if err != nil {
		t.Fatal(err)
	}
	devZip, err := deps.RequireDependencyZIP("abapgit-dev")
	if err != nil {
		t.Fatal(err)
	}
	inj, err := deps.BuildInjector(standalone, devZip, "$ZGIT_DEV")
	if err != nil {
		t.Fatal(err)
	}
	removeInjector(context.Background(), adt.NewClient(srv.URL, "TESTUSER", "secret"), inj)

	mu.Lock()
	defer mu.Unlock()
	if len(deleted) != len(inj.Programs) {
		t.Fatalf("deleted %v, want all %d injector programs", deleted, len(inj.Programs))
	}
	for i, p := range inj.Programs {
		if !strings.HasSuffix(deleted[i], "/"+strings.ToLower(p.Name)) {
			t.Errorf("delete %d is %s, want %s", i, deleted[i], p.Name)
		}
	}
	if last := deleted[len(deleted)-1]; !strings.HasSuffix(last, "/"+strings.ToLower(deps.InjectorName)) {
		t.Errorf("last delete is %s, want the injector %s", last, deps.InjectorName)
	}
}

// abapGit's migration rewrites an outdated ZIF_APACK_MANIFEST where it is, so
// with an allowlist its package is checked; a failed lookup refuses, and
// without an allowlist nothing is sent.
func TestCheckApackManifestPackage(t *testing.T) {
	allow := adt.SafetyConfig{AllowedPackages: []string{"$ZGIT_DEV*", "$TMP"}}
	answer := func(pkg string, err error) (func(context.Context, string, int) (*adt.TableContentsResult, error), *int) {
		calls := 0
		return func(context.Context, string, int) (*adt.TableContentsResult, error) {
			calls++
			if err != nil {
				return nil, err
			}
			if pkg == "" {
				return &adt.TableContentsResult{}, nil
			}
			return &adt.TableContentsResult{Rows: []map[string]interface{}{{"DEVCLASS": pkg}}}, nil
		}, &calls
	}
	cases := []struct {
		name    string
		safety  adt.SafetyConfig
		pkg     string
		err     error
		refused bool
		calls   int
	}{
		{"absent", allow, "", nil, false, 1},
		{"in $TMP", allow, "$TMP", nil, false, 1},
		{"outside", allow, "ZFOREIGN", nil, true, 1},
		{"lookup fails", allow, "", errors.New("503"), true, 1},
		{"no allowlist", adt.SafetyConfig{}, "ZFOREIGN", nil, false, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			q, calls := answer(c.pkg, c.err)
			err := checkApackManifestPackage(context.Background(), c.safety, q)
			if (err != nil) != c.refused {
				t.Fatalf("refused=%v, want %v (err %v)", err != nil, c.refused, err)
			}
			if *calls != c.calls {
				t.Fatalf("%d lookups, want %d", *calls, c.calls)
			}
		})
	}
}
