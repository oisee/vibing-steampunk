package deps

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// The abapGit injector: how the developer version of abapGit (global
// ZCL_ABAPGIT_* classes in $ZGIT_DEV, which ZCL_VSP_GIT_SERVICE needs) gets
// into a system that has nothing but ADT.
//
// ADT can write programs, but abapGit's ~600 objects of a dozen types are
// not something to recreate through ADT one by one -- abapGit itself knows
// how to deserialize them. So vsp writes one program, ZABAPGIT_INJECT: the
// standalone abapGit (which has the whole of abapGit as local classes) plus a
// block that, run as a background job, does abapGit's offline import of the
// developer version's zip into $ZGIT_DEV. The zip travels inside the system
// as base64 in string literals of small payload programs
// ZABAPGIT_INJECT_P01..Pnn, each with a FORM payload the injector calls.
//
// The payload cannot sit in the injector itself: abapGit's standalone source
// already fills most of a program's load, and ~11,000 more literals make the
// generation fail with GEN_TOO_MANY_CBS.

//go:embed inject_main.abap
var injectTemplate string

// InjectorName is the injector program's name; payload programs are
// InjectorName + "_P01" and so on.
const InjectorName = "ZABAPGIT_INJECT"

const (
	// injectLineChars is how many base64 characters one literal line holds:
	// "  APPEND `" + 200 + "` TO ct_b64." is 222 characters, inside ABAP's
	// 255-character source line.
	injectLineChars = 200
	// injectLinesPerProgram is how many literal lines one payload program
	// holds (~440 KB of source).
	injectLinesPerProgram = 2000
)

// InjectorProgram is one program of the injector, in deployment order.
type InjectorProgram struct {
	Name   string
	Source string
}

// Injector is what BuildInjector produces: the payload programs, then the
// injector itself.
type Injector struct {
	Programs []InjectorProgram
	Package  string // where the injector unpacks abapGit
	Version  string // abapGit version of the payload
	ZipBytes int
	SHA256   string // upper-case hex of the zip
}

var standaloneVersionRe = regexp.MustCompile(`(?m)^\s*CONSTANTS c_abap_version TYPE string VALUE '([0-9.]+)'`)

// BuildInjector builds the injector from abapGit's standalone source and
// the offline zip of abapGit's developer version (src/ and .abapgit.xml of
// the abapGit repository). Both must be the same abapGit version: the
// standalone program deserializes, and an older one may not know an object
// format of a newer src/. targetPackage is the local package abapGit goes
// into ($ZGIT_DEV in abapGit's own instructions).
func BuildInjector(standalone string, devZip []byte, targetPackage string) (*Injector, error) {
	targetPackage = strings.ToUpper(strings.TrimSpace(targetPackage))
	if !strings.HasPrefix(targetPackage, "$") || len(targetPackage) > 30 {
		return nil, fmt.Errorf("target package %q: a local ($) package name of at most 30 characters", targetPackage)
	}

	standaloneVersion, err := versionOfStandalone(standalone)
	if err != nil {
		return nil, err
	}
	devVersion, err := versionOfDevZip(devZip)
	if err != nil {
		return nil, err
	}
	if standaloneVersion != devVersion {
		return nil, fmt.Errorf("abapGit standalone is %s but the developer-version zip is %s; they must match",
			standaloneVersion, devVersion)
	}

	src := strings.Split(strings.ReplaceAll(standalone, "\r\n", "\n"), "\n")
	if !strings.HasPrefix(strings.ToUpper(strings.TrimSpace(src[0])), "REPORT ZABAPGIT_STANDALONE") {
		return nil, fmt.Errorf("not abapGit's standalone program: first line is %q", src[0])
	}
	iInit, iStart := -1, -1
	for i, l := range src {
		switch strings.TrimSpace(l) {
		case "INITIALIZATION.":
			iInit = i
		case "START-OF-SELECTION.":
			iStart = i
		}
	}
	ok := iInit >= 0 && iStart > iInit+2 && iStart+1 < len(src) &&
		strings.HasPrefix(strings.TrimSpace(src[iInit+1]), "PERFORM adjust_toolbar") &&
		strings.TrimSpace(src[iStart+1]) == "PERFORM run."
	for i := iInit + 3; ok && i < iStart; i++ {
		ok = strings.TrimSpace(src[i]) == ""
	}
	if !ok {
		return nil, fmt.Errorf("abapGit's standalone program does not end the way the injector expects " +
			"(INITIALIZATION with two statements, then START-OF-SELECTION. PERFORM run.)")
	}

	sum := sha256.Sum256(devZip)
	b64 := base64.StdEncoding.EncodeToString(devZip)
	var lines []string
	for i := 0; i < len(b64); i += injectLineChars {
		lines = append(lines, b64[i:min(i+injectLineChars, len(b64))])
	}
	nPrograms := (len(lines) + injectLinesPerProgram - 1) / injectLinesPerProgram
	if nPrograms > 99 {
		return nil, fmt.Errorf("zip of %d bytes needs %d payload programs; at most 99", len(devZip), nPrograms)
	}

	inj := &Injector{
		Package:  targetPackage,
		Version:  devVersion,
		ZipBytes: len(devZip),
		SHA256:   strings.ToUpper(hex.EncodeToString(sum[:])),
	}
	var names, performs []string
	for p := 0; p < nPrograms; p++ {
		name := fmt.Sprintf("%s_P%02d", InjectorName, p+1)
		names = append(names, name)
		performs = append(performs, fmt.Sprintf("  PERFORM payload_part USING '%s' CHANGING lt_b64.", name))
		chunk := lines[p*injectLinesPerProgram : min((p+1)*injectLinesPerProgram, len(lines))]
		var b strings.Builder
		fmt.Fprintf(&b, "* %s: part %d of %d of the abapGit %s offline zip, base64,\n", name, p+1, nPrograms, devVersion)
		fmt.Fprintf(&b, "* in string literals. %s calls FORM payload; generated by vsp.\n", InjectorName)
		fmt.Fprintf(&b, "REPORT %s.\n\n", strings.ToLower(name))
		b.WriteString("FORM payload CHANGING ct_b64 TYPE string_table.\n")
		for _, l := range chunk {
			fmt.Fprintf(&b, "  APPEND `%s` TO ct_b64.\n", l)
		}
		b.WriteString("ENDFORM.\n")
		inj.Programs = append(inj.Programs, InjectorProgram{Name: name, Source: b.String()})
	}

	block := strings.NewReplacer(
		"{{PROG}}", InjectorName,
		"{{PKG}}", targetPackage,
		"{{VERSION}}", devVersion,
		"{{PAYLOADS}}", fmt.Sprintf("%s..%s", names[0], names[len(names)-1]),
		"{{BYTES}}", strconv.Itoa(len(devZip)),
		"{{SHA256}}", inj.SHA256,
		"{{PERFORMS}}", strings.Join(performs, "\n"),
	).Replace(injectTemplate)

	out := make([]string, 0, len(src)+200)
	out = append(out, fmt.Sprintf("REPORT %s LINE-SIZE 100.", strings.ToLower(InjectorName)))
	out = append(out, src[1:iInit]...)
	out = append(out, strings.TrimRight(block, "\n"), strings.Repeat("*", 70))
	// INITIALIZATION sets up the GUI; in a background job there is none.
	out = append(out, src[iInit], "  IF sy-batch = abap_false.", src[iInit+1], src[iInit+2], "  ENDIF.")
	out = append(out, src[iInit+3:iStart]...)
	out = append(out, src[iStart], "  IF sy-batch = abap_true.", "    PERFORM inject.", "  ELSE.",
		"    PERFORM run.", "  ENDIF.")
	out = append(out, src[iStart+2:]...)
	inj.Programs = append(inj.Programs, InjectorProgram{Name: InjectorName, Source: strings.Join(out, "\n")})
	return inj, nil
}

func versionOfStandalone(src string) (string, error) {
	m := standaloneVersionRe.FindStringSubmatch(src)
	if m == nil {
		return "", fmt.Errorf("abapGit standalone source: no c_abap_version constant")
	}
	return m[1], nil
}

// versionOfDevZip reads the version constant from the zip's
// src/zif_abapgit_version.intf.abap, and checks that the zip is an abapGit
// offline zip at all (.abapgit.xml at its root).
func versionOfDevZip(devZip []byte) (string, error) {
	r, err := zip.NewReader(bytes.NewReader(devZip), int64(len(devZip)))
	if err != nil {
		return "", fmt.Errorf("developer-version zip: %w", err)
	}
	hasDot := false
	version := ""
	for _, f := range r.File {
		switch f.Name {
		case ".abapgit.xml":
			hasDot = true
		case "src/zif_abapgit_version.intf.abap":
			rc, err := f.Open()
			if err != nil {
				return "", err
			}
			b, err := io.ReadAll(rc)
			rc.Close()
			if err != nil {
				return "", err
			}
			if m := standaloneVersionRe.FindStringSubmatch(string(b)); m != nil {
				version = m[1]
			}
		}
	}
	if !hasDot {
		return "", fmt.Errorf("developer-version zip has no .abapgit.xml at its root")
	}
	if version == "" {
		return "", fmt.Errorf("developer-version zip: no version in src/zif_abapgit_version.intf.abap")
	}
	return version, nil
}

// StandaloneSource returns the source of abapGit's standalone program from
// the embedded standalone zip.
func StandaloneSource() (string, error) {
	data, err := RequireDependencyZIP("abapgit-standalone")
	if err != nil {
		return "", err
	}
	files, err := UnzipInMemory(data)
	if err != nil {
		return "", err
	}
	for _, f := range files {
		if f.ObjectType == "PROG" && !f.IsXML && f.IncludeType == "" {
			return f.Content, nil
		}
	}
	return "", fmt.Errorf("embedded abapgit-standalone.zip has no program source")
}

var (
	dotAbapGitStartRe = regexp.MustCompile(`<STARTING_FOLDER>([^<]*)</STARTING_FOLDER>`)
	dotAbapGitLogicRe = regexp.MustCompile(`<FOLDER_LOGIC>([^<]*)</FOLDER_LOGIC>`)
)

// DestinationPackages lists every package abapGit's import of devZip writes
// into, the target package first. abapGit maps each folder under the
// starting folder to a package of its own; under PREFIX folder logic, src/ui/pages
// becomes <target>_UI_PAGES (zcl_abapgit_folder_logic->path_to_package). Any
// other folder logic is refused rather than guessed.
func DestinationPackages(devZip []byte, targetPackage string) ([]string, error) {
	targetPackage = strings.ToUpper(strings.TrimSpace(targetPackage))
	r, err := zip.NewReader(bytes.NewReader(devZip), int64(len(devZip)))
	if err != nil {
		return nil, fmt.Errorf("developer-version zip: %w", err)
	}
	var dot string
	for _, f := range r.File {
		if f.Name == ".abapgit.xml" {
			rc, err := f.Open()
			if err != nil {
				return nil, fmt.Errorf("developer-version zip: .abapgit.xml: %w", err)
			}
			b, err := io.ReadAll(rc)
			_ = rc.Close()
			if err != nil {
				return nil, fmt.Errorf("developer-version zip: .abapgit.xml: %w", err)
			}
			dot = string(b)
		}
	}
	start, logic := dotAbapGitStartRe.FindStringSubmatch(dot), dotAbapGitLogicRe.FindStringSubmatch(dot)
	if start == nil || logic == nil {
		return nil, fmt.Errorf("developer-version zip: .abapgit.xml with STARTING_FOLDER and FOLDER_LOGIC not found")
	}
	if strings.ToUpper(strings.TrimSpace(logic[1])) != "PREFIX" {
		return nil, fmt.Errorf("developer-version zip: folder logic %q; only PREFIX is supported", logic[1])
	}
	root := strings.Trim(strings.TrimSpace(start[1]), "/") + "/"

	seen := map[string]bool{targetPackage: true}
	pkgs := []string{targetPackage}
	for _, f := range r.File {
		if !strings.HasPrefix(f.Name, root) {
			continue
		}
		dir := strings.TrimPrefix(f.Name, root)
		if i := strings.LastIndex(dir, "/"); i >= 0 {
			dir = dir[:i]
		} else {
			continue // a file in the starting folder: the target package
		}
		pkg := targetPackage
		for _, seg := range strings.Split(dir, "/") {
			if seg == "" {
				continue
			}
			pkg += "_" + strings.ToUpper(seg)
			if !seen[pkg] {
				seen[pkg] = true
				pkgs = append(pkgs, pkg)
			}
		}
	}
	sort.Strings(pkgs[1:])
	return pkgs, nil
}
