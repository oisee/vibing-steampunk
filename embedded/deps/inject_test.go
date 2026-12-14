package deps

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"math/rand"
	"regexp"
	"strings"
	"testing"
)

// A miniature standalone program with the shape BuildInjector relies on.
func syntheticStandalone(version string) string {
	return strings.Join([]string{
		"REPORT zabapgit_standalone LINE-SIZE 100.",
		"INTERFACE zif_abapgit_version.",
		"  CONSTANTS c_abap_version TYPE string VALUE '" + version + "' ##NO_TEXT.",
		"ENDINTERFACE.",
		"FORM run.",
		"ENDFORM.",
		"INITIALIZATION.",
		"  PERFORM adjust_toolbar USING '1001'.",
		"  lcl_password_dialog=>on_screen_init( ).",
		"",
		"START-OF-SELECTION.",
		"  PERFORM run.",
		"",
		"AT SELECTION-SCREEN.",
	}, "\n")
}

// A synthetic offline zip: .abapgit.xml, the version interface and filler
// of the given size that does not compress, so the payload spans programs.
func syntheticDevZip(t *testing.T, version string, filler int) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	add := func(name string, data []byte) {
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	add(".abapgit.xml", []byte("<asx:abap/>"))
	add("src/zif_abapgit_version.intf.abap",
		[]byte("INTERFACE zif_abapgit_version PUBLIC.\n  CONSTANTS c_abap_version TYPE string VALUE '"+version+"' ##NO_TEXT.\nENDINTERFACE.\n"))
	noise := make([]byte, filler)
	rand.New(rand.NewSource(1)).Read(noise)
	add("src/zfiller.prog.abap", noise)
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

var appendLiteral = regexp.MustCompile("^  APPEND `([A-Za-z0-9+/=]*)` TO ct_b64\\.$")

func TestBuildInjectorPayloadRoundTrips(t *testing.T) {
	devZip := syntheticDevZip(t, "9.8.7", 850_000) // ~1.13 MB base64, ~5700 lines: 3 payload programs
	inj, err := BuildInjector(syntheticStandalone("9.8.7"), devZip, "$zgit_dev")
	if err != nil {
		t.Fatal(err)
	}
	if inj.Package != "$ZGIT_DEV" || inj.Version != "9.8.7" || inj.ZipBytes != len(devZip) {
		t.Errorf("got package %s version %s bytes %d", inj.Package, inj.Version, inj.ZipBytes)
	}
	sum := sha256.Sum256(devZip)
	if inj.SHA256 != strings.ToUpper(hex.EncodeToString(sum[:])) {
		t.Errorf("sha256 %s", inj.SHA256)
	}
	if n := len(inj.Programs); n != 4 {
		t.Fatalf("%d programs; want 3 payload programs and the injector", n)
	}

	// The payload programs, read the way ABAP will, give back the zip.
	var b64 strings.Builder
	for i, p := range inj.Programs[:3] {
		want := []string{"ZABAPGIT_INJECT_P01", "ZABAPGIT_INJECT_P02", "ZABAPGIT_INJECT_P03"}[i]
		if p.Name != want {
			t.Errorf("program %d is %s; want %s", i, p.Name, want)
		}
		if !strings.Contains(p.Source, "\nREPORT "+strings.ToLower(want)+".\n") ||
			!strings.Contains(p.Source, "\nFORM payload CHANGING ct_b64 TYPE string_table.\n") ||
			!strings.HasSuffix(p.Source, "\nENDFORM.\n") {
			t.Errorf("%s is not a report with FORM payload", p.Name)
		}
		for _, line := range strings.Split(p.Source, "\n") {
			if len(line) > 255 {
				t.Fatalf("%s has a line of %d characters; ABAP allows 255", p.Name, len(line))
			}
			if m := appendLiteral.FindStringSubmatch(line); m != nil {
				b64.WriteString(m[1])
			}
		}
	}
	got, err := base64.StdEncoding.DecodeString(b64.String())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, devZip) {
		t.Fatalf("payload decodes to %d bytes, not the zip's %d", len(got), len(devZip))
	}

	// The injector: renamed, calls every payload program, checks length and
	// hash, runs the import in batch and abapGit in dialog -- and does not
	// read sources.
	main := inj.Programs[3]
	if main.Name != "ZABAPGIT_INJECT" {
		t.Fatalf("last program is %s", main.Name)
	}
	for _, want := range []string{
		"REPORT zabapgit_inject LINE-SIZE 100.\n",
		"PERFORM payload_part USING 'ZABAPGIT_INJECT_P01' CHANGING lt_b64.",
		"PERFORM payload_part USING 'ZABAPGIT_INJECT_P03' CHANGING lt_b64.",
		"PERFORM payload IN PROGRAM (iv_program) CHANGING ct_b64 IF FOUND.",
		"CONSTANTS lc_package TYPE devclass VALUE '$ZGIT_DEV'.",
		"CONSTANTS lc_sha256 TYPE string VALUE `" + inj.SHA256 + "`.",
		"START-OF-SELECTION.\n  IF sy-batch = abap_true.\n    PERFORM inject.\n  ELSE.\n    PERFORM run.\n  ENDIF.",
		"INITIALIZATION.\n  IF sy-batch = abap_false.\n  PERFORM adjust_toolbar",
		"AT SELECTION-SCREEN.",
	} {
		if !strings.Contains(main.Source, want) {
			t.Errorf("injector lacks %q", want)
		}
	}
	for _, unwanted := range []string{"READ REPORT", "{{", "zabapgit_standalone"} {
		if strings.Contains(main.Source, unwanted) {
			t.Errorf("injector contains %q", unwanted)
		}
	}
	// An object of the zip that lives in another package is refused, never
	// approved: approving it would overwrite it outside the checked package.
	refusal := "IF ls_checks-warning_package IS NOT INITIAL."
	at := strings.Index(main.Source, refusal)
	if at < 0 {
		t.Error("injector does not refuse objects that live in another package")
	} else {
		block := main.Source[at:]
		block = block[:strings.Index(block, "ENDIF.")]
		if !strings.Contains(block, "INJECT ERROR") || !strings.Contains(block, "RETURN.") {
			t.Errorf("foreign-package refusal does not log an error and return:\n%s", block)
		}
		if strings.Index(main.Source, "li_repo->deserialize(") < at {
			t.Error("deserialize runs before the foreign-package refusal")
		}
	}
	// get_repo_from_package also returns a repository on a super- or
	// subpackage; reusing it would import outside the checked package.
	pkgCheck := "ELSEIF li_repo->get_package( ) <> lc_package."
	if at := strings.Index(main.Source, pkgCheck); at < 0 {
		t.Error("injector reuses a repository without checking that it sits on the target package")
	} else {
		block := main.Source[at:]
		block = block[:strings.Index(block, "ELSEIF li_repo->is_offline")]
		if !strings.Contains(block, "INJECT ERROR") || !strings.Contains(block, "RETURN.") {
			t.Errorf("foreign-repository refusal does not log an error and return:\n%s", block)
		}
		if at > strings.Index(main.Source, "li_repo->set_files_remote(") {
			t.Error("files are handed to the repository before its package is checked")
		}
	}
	// A package move or a change that loses table data refuses the import.
	for _, action := range []string{"packmove", "data_loss", "delete_tabl_with_data"} {
		if !strings.Contains(main.Source, "<ls_over>-action = zif_abapgit_objects=>c_deserialize_action-"+action+"\n") &&
			!strings.Contains(main.Source, "<ls_over>-action = zif_abapgit_objects=>c_deserialize_action-"+action+".") {
			t.Errorf("injector does not refuse the %s action", action)
		}
	}
	for _, table := range []string{"ls_checks-data_loss", "ls_checks-delete_tabl_with_data"} {
		at := strings.Index(main.Source, "LOOP AT "+table+" ASSIGNING")
		if at < 0 {
			t.Errorf("injector ignores abapGit's %s check table", table)
			continue
		}
		body := main.Source[at:]
		body = body[:strings.Index(body, "ENDLOOP.")]
		if !strings.Contains(body, "lv_risky = lv_risky + 1.") {
			t.Errorf("%s entries do not count as refusals:\n%s", table, body)
		}
		if at > strings.Index(main.Source, "IF lv_risky > 0.") {
			t.Errorf("%s is counted after the refusal decision", table)
		}
	}
	if at := strings.Index(main.Source, "IF lv_risky > 0."); at < 0 {
		t.Error("injector does not stop on a package move or data loss")
	} else {
		block := main.Source[at:]
		block = block[:strings.Index(block, "ENDIF.")]
		if !strings.Contains(block, "INJECT ERROR") || !strings.Contains(block, "RETURN.") {
			t.Errorf("risky-action refusal does not log an error and return:\n%s", block)
		}
		if at > strings.Index(main.Source, "li_repo->deserialize(") {
			t.Error("deserialize runs before the risky-action refusal")
		}
	}
	// The three approvals: overwrite entries, requirements, dependencies.
	if n := strings.Count(main.Source, "decision = zif_abapgit_definitions=>c_yes"); n != 3 {
		t.Errorf("injector approves %d check groups, want 3 (a package warning approved?)", n)
	}
	if strings.Count(main.Source, "PERFORM payload_part USING") != 3 {
		t.Errorf("injector calls %d payload programs", strings.Count(main.Source, "PERFORM payload_part USING"))
	}
	if strings.Index(main.Source, "FORM inject.") > strings.Index(main.Source, "INITIALIZATION.") {
		t.Error("FORM inject comes after the event blocks")
	}
}

func TestBuildInjectorRefuses(t *testing.T) {
	devZip := syntheticDevZip(t, "1.2.3", 10)
	cases := map[string]struct {
		standalone string
		zip        []byte
		pkg        string
		want       string
	}{
		"version mismatch":  {syntheticStandalone("1.2.4"), devZip, "$ZGIT_DEV", "must match"},
		"transportable pkg": {syntheticStandalone("1.2.3"), devZip, "ZGIT_DEV", "local ($) package"},
		"not standalone": {strings.Replace(syntheticStandalone("1.2.3"), "REPORT zabapgit_standalone", "REPORT zother", 1),
			devZip, "$ZGIT_DEV", "not abapGit's standalone"},
		"changed tail": {strings.Replace(syntheticStandalone("1.2.3"), "  PERFORM run.", "  PERFORM start.", 1),
			devZip, "$ZGIT_DEV", "does not end the way"},
		"not a zip": {syntheticStandalone("1.2.3"), []byte("nope"), "$ZGIT_DEV", "developer-version zip"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := BuildInjector(c.standalone, c.zip, c.pkg)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("got %v; want an error containing %q", err, c.want)
			}
		})
	}
}

// The embedded standalone program and developer-version zip are one abapGit
// release, so this build can make an injector.
func TestEmbeddedAbapGitBuildsAnInjector(t *testing.T) {
	src, err := StandaloneSource()
	if err != nil {
		t.Fatal(err)
	}
	inj, err := BuildInjector(src, AbapGitFull, "$ZGIT_DEV")
	if err != nil {
		t.Fatal(err)
	}
	if len(inj.Programs) < 2 {
		t.Fatalf("%d programs", len(inj.Programs))
	}
}

// The embedded developer version writes into its target and, by PREFIX
// folder logic, one subpackage per folder: src/ui/pages -> <target>_UI_PAGES.
func TestDestinationPackagesOfTheEmbeddedZip(t *testing.T) {
	pkgs, err := DestinationPackages(AbapGitFull, "$zgit_dev")
	if err != nil {
		t.Fatal(err)
	}
	if pkgs[0] != "$ZGIT_DEV" {
		t.Fatalf("first package is %s, want the target", pkgs[0])
	}
	has := map[string]bool{}
	for _, p := range pkgs {
		has[p] = true
		if len(p) > 30 {
			t.Errorf("%s exceeds 30 characters", p)
		}
	}
	for _, want := range []string{"$ZGIT_DEV_UI", "$ZGIT_DEV_UI_PAGES", "$ZGIT_DEV_GIT_ZLIB", "$ZGIT_DEV_REPO_STAGE"} {
		if !has[want] {
			t.Errorf("missing %s in %v", want, pkgs)
		}
	}
	if len(pkgs) < 40 {
		t.Errorf("only %d packages; the zip has about 50 folders", len(pkgs))
	}
}

func TestDestinationPackagesRefusesOtherFolderLogic(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create(".abapgit.xml")
	_, _ = w.Write([]byte("<STARTING_FOLDER>/src/</STARTING_FOLDER><FOLDER_LOGIC>FULL</FOLDER_LOGIC>"))
	_ = zw.Close()
	if _, err := DestinationPackages(buf.Bytes(), "$ZGIT_DEV"); err == nil || !strings.Contains(err.Error(), "only PREFIX") {
		t.Fatalf("want a refusal of FULL folder logic, got %v", err)
	}
	if _, err := DestinationPackages([]byte("not a zip"), "$ZGIT_DEV"); err == nil {
		t.Fatal("a broken zip was accepted")
	}
}
