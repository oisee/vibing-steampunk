package deps

import (
	"archive/zip"
	"bytes"
	"strings"
	"testing"
)

func TestGetDependencyZIP(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		wantData bool
	}{
		{name: "standalone-lowercase", input: "abapgit-standalone", wantData: true},
		{name: "standalone-uppercase", input: "ABAPGIT-STANDALONE", wantData: true},
		{name: "full", input: "abapgit-full", wantData: true},
		{name: "dev-alias-trimmed", input: "  abapgit-dev  ", wantData: true},
		{name: "unknown", input: "does-not-exist", wantData: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := GetDependencyZIP(tt.input)
			if tt.wantData && got == nil {
				t.Fatalf("expected ZIP data for %q, got nil", tt.input)
			}
			if !tt.wantData && got != nil {
				t.Fatalf("expected nil for %q, got %d bytes", tt.input, len(got))
			}
		})
	}
}

// The archives are embedded at build time, so a build can know a dependency and
// still carry zero bytes of it — which is the state this repository is in for
// abapGit. A nil check let that through, the caller unpacked nothing, and the
// install reported success.
func TestRequireDependencyZIPRejectsAnEmptyArchive(t *testing.T) {
	for _, name := range []string{"abapgit-standalone", "abapgit-full"} {
		if len(GetDependencyZIP(name)) > 0 {
			t.Skipf("%s is embedded in this build, nothing to prove", name)
		}
		_, err := RequireDependencyZIP(name)
		if err == nil {
			t.Fatalf("%s is empty and must be refused", name)
		}
		if !strings.Contains(err.Error(), "vsp rfc export") {
			t.Fatalf("the error must say how to produce the archive, got: %v", err)
		}
	}
}

// The developer version goes in through the injector only; the object-by-object
// deployers must refuse it, embedded or not.
func TestRequireDeployableZIPRefusesTheDeveloperVersion(t *testing.T) {
	for _, name := range []string{"abapgit-full", "abapgit-dev", " ABAPGIT-FULL "} {
		_, err := RequireDeployableZIP(name)
		if err == nil {
			t.Fatalf("%q must be refused by the object-by-object deployers", name)
		}
		if !strings.Contains(err.Error(), "install abapgit --edition dev") {
			t.Fatalf("the error must point at the installer, got: %v", err)
		}
	}
	if _, err := RequireDeployableZIP("not-a-dependency"); err == nil {
		t.Fatal("an unknown dependency must still be refused")
	}
}

func TestRequireDependencyZIPRejectsAnUnknownName(t *testing.T) {
	if _, err := RequireDependencyZIP("not-a-dependency"); err == nil {
		t.Fatal("an unknown dependency must be refused")
	}
}

func TestIsAbapGitDeveloperVersion(t *testing.T) {
	for name, c := range map[string]struct {
		zip  []byte
		want bool
	}{
		"developer version": {AbapGitFull, true},
		"standalone":        {AbapGitStandalone, false},
	} {
		files, err := UnzipInMemory(c.zip)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := IsAbapGitDeveloperVersion(files); got != c.want {
			t.Errorf("%s: IsAbapGitDeveloperVersion = %v, want %v", name, got, c.want)
		}
	}
}

// Only abapGit's class counts: a program of the same name is not abapGit.
func TestIsAbapGitDeveloperVersionNeedsTheClass(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("src/zcl_abapgit_repo_srv.prog.abap")
	_, _ = w.Write([]byte("REPORT zcl_abapgit_repo_srv.\n"))
	_ = zw.Close()
	files, err := UnzipInMemory(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 || files[0].ObjectType != "PROG" {
		t.Fatalf("fixture did not parse as a program: %+v", files)
	}
	if IsAbapGitDeveloperVersion(files) {
		t.Error("a program named ZCL_ABAPGIT_REPO_SRV was taken for abapGit")
	}
}
