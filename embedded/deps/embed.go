// Package deps provides embedded dependency packages (abapGit, etc.) for deployment.
package deps

import (
	"archive/zip"
	"bytes"
	_ "embed"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Embedded dependency ZIPs.
//
// abapgit-standalone.zip: abapGit's standalone program (zabapgit_standalone.prog.abap).
// abapgit-full.zip: the developer version as an abapGit offline zip, the
// same abapGit release as the standalone program --
//
//	git -C abapGit archive --format=zip -9 -o abapgit-full.zip v1.134.0 src .abapgit.xml
//
// It is installed by `vsp install abapgit --edition dev` through the
// injector (inject.go), not object by object.

//go:embed abapgit-standalone.zip
var AbapGitStandalone []byte

//go:embed abapgit-full.zip
var AbapGitFull []byte

// DependencyInfo describes an available dependency package.
type DependencyInfo struct {
	Name        string // e.g., "abapgit-standalone", "abapgit-dev"
	Description string
	Package     string   // Target SAP package
	Available   bool     // Whether ZIP is embedded
	FileCount   int      // Number of files in ZIP
	Objects     []string // Object names (populated on load)
}

// GetAvailableDependencies returns list of embedded dependencies.
func GetAvailableDependencies() []DependencyInfo {
	return []DependencyInfo{
		{
			Name:        "abapgit-standalone",
			Description: "abapGit standalone program (single file ZABAPGIT)",
			Package:     "$ABAPGIT",
			Available:   len(AbapGitStandalone) > 0,
		},
		{
			Name:        "abapgit-full",
			Description: "abapGit developer version (global classes in $ZGIT_DEV), offline zip",
			Package:     "$ZGIT_DEV",
			Available:   len(AbapGitFull) > 0,
		},
	}
}

// GetDependencyZIP returns embedded ZIP bytes for a named dependency.
// Returns nil when the dependency is unknown or not embedded in this build.
func GetDependencyZIP(name string) []byte {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "abapgit-standalone":
		return AbapGitStandalone
	case "abapgit-full", "abapgit-dev":
		return AbapGitFull
	default:
		return nil
	}
}

// RequireDependencyZIP returns a dependency's bytes, or an error saying exactly
// what is wrong and what to do about it.
//
// The distinction it draws is the one that used to be missed: a dependency can
// be *known* and still be empty, because the archive is embedded at build time
// and this build was made without it. A nil check alone lets those zero bytes
// through, and the caller then unpacks nothing and reports success — the worst
// possible outcome for an install command.
func RequireDependencyZIP(name string) ([]byte, error) {
	zipData := GetDependencyZIP(name)
	if zipData == nil {
		var known []string
		for _, d := range GetAvailableDependencies() {
			known = append(known, d.Name)
		}
		return nil, fmt.Errorf("unknown dependency %q; this build knows: %s",
			name, strings.Join(known, ", "))
	}
	if len(zipData) == 0 {
		pkg := "$ABAPGIT"
		for _, d := range GetAvailableDependencies() {
			if strings.EqualFold(d.Name, name) && d.Package != "" {
				pkg = d.Package
			}
		}
		return nil, fmt.Errorf("dependency %q is not embedded in this build (the archive is empty). "+
			"Produce it from a system that already has it — `vsp rfc export '%s' -o %s.zip` — then either "+
			"deploy that file directly, or place it in embedded/deps/ and rebuild", name, pkg, name)
	}
	return zipData, nil
}

// RequireDeployableZIP is RequireDependencyZIP for the deployers that write an
// archive one object at a time (vsp copy, the DeployZip tool). The abapGit
// developer version is not one of those archives: written object by object it
// half-creates hundreds of objects that do not activate, so it is refused here
// and installed with "vsp install abapgit --edition dev" instead.
func RequireDeployableZIP(name string) ([]byte, error) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "abapgit-full", "abapgit-dev":
		return nil, fmt.Errorf("%q is the abapGit developer version, which cannot be deployed object by object; "+
			"install it with `vsp install abapgit --edition dev`", name)
	}
	return RequireDependencyZIP(name)
}

// ABAPFile represents a parsed ABAP source file from abapGit ZIP.
type ABAPFile struct {
	// File info
	Path     string // Original path in ZIP (e.g., "src/zcl_example.clas.abap")
	Filename string // Just filename (e.g., "zcl_example.clas.abap")

	// Parsed info
	ObjectType  string // CLAS, INTF, PROG, FUGR, FUNC, DDLS, BDEF, SRVD, etc.
	ObjectName  string // ZCL_EXAMPLE, ZIF_EXAMPLE, etc.
	IncludeType string // For classes: "", "locals_def", "locals_imp", "testclasses", "macros"
	IsXML       bool   // True for .xml metadata files

	// Content
	Content string
}

// DeploymentOrder returns files sorted by deployment order.
// Interfaces first, then classes (with includes grouped), then others.
func DeploymentOrder(files []ABAPFile) []ABAPFile {
	// Priority order for object types
	typePriority := map[string]int{
		"INTF": 1,  // Interfaces first (no dependencies)
		"DOMA": 2,  // Domains
		"DTEL": 3,  // Data elements
		"TABL": 4,  // Tables/structures
		"DDLS": 5,  // CDS views
		"CLAS": 6,  // Classes (depend on interfaces)
		"PROG": 7,  // Programs
		"FUGR": 8,  // Function groups
		"FUNC": 9,  // Function modules
		"BDEF": 10, // Behavior definitions
		"SRVD": 11, // Service definitions
		"SRVB": 12, // Service bindings
	}

	// Include priority within a class
	includePriority := map[string]int{
		"":            1, // Main source first
		"locals_def":  2, // Local definitions
		"locals_imp":  3, // Local implementations
		"macros":      4, // Macros
		"testclasses": 5, // Test classes last
	}

	sorted := make([]ABAPFile, len(files))
	copy(sorted, files)

	sort.SliceStable(sorted, func(i, j int) bool {
		fi, fj := sorted[i], sorted[j]

		// XML files go with their source
		if fi.IsXML != fj.IsXML {
			return !fi.IsXML // Source before XML
		}

		// Sort by object type priority
		pi := typePriority[fi.ObjectType]
		pj := typePriority[fj.ObjectType]
		if pi == 0 {
			pi = 99
		}
		if pj == 0 {
			pj = 99
		}
		if pi != pj {
			return pi < pj
		}

		// Same type - sort by name
		if fi.ObjectName != fj.ObjectName {
			return fi.ObjectName < fj.ObjectName
		}

		// Same object - sort by include type
		ii := includePriority[fi.IncludeType]
		ij := includePriority[fj.IncludeType]
		return ii < ij
	})

	return sorted
}

// ParseAbapGitFilename extracts object info from abapGit filename.
// Examples:
//
//	zcl_example.clas.abap          → CLAS, ZCL_EXAMPLE, ""
//	zcl_example.clas.locals_def.abap → CLAS, ZCL_EXAMPLE, "locals_def"
//	zcl_example.clas.testclasses.abap → CLAS, ZCL_EXAMPLE, "testclasses"
//	zif_example.intf.abap          → INTF, ZIF_EXAMPLE, ""
//	zexample.prog.abap             → PROG, ZEXAMPLE, ""
//	zexample.fugr.abap             → FUGR, ZEXAMPLE, ""
//	zexample.ddls.asddls           → DDLS, ZEXAMPLE, ""
//	zcl_example.clas.xml           → CLAS, ZCL_EXAMPLE, "" (XML metadata)
func ParseAbapGitFilename(filename string) (objectType, objectName, includeType string, isXML bool) {
	// Remove directory path
	filename = filepath.Base(filename)

	// Check for XML
	isXML = strings.HasSuffix(filename, ".xml")
	if isXML {
		filename = strings.TrimSuffix(filename, ".xml")
	} else {
		// Remove source extension
		for _, ext := range []string{".abap", ".asddls", ".asbdef", ".srvdsrv"} {
			if strings.HasSuffix(filename, ext) {
				filename = strings.TrimSuffix(filename, ext)
				break
			}
		}
	}

	// Split by dots
	parts := strings.Split(filename, ".")
	if len(parts) < 2 {
		return "", "", "", isXML
	}

	objectName = strings.ToUpper(parts[0])

	// Map abapGit type suffix to SAP type
	typeMap := map[string]string{
		"clas": "CLAS",
		"intf": "INTF",
		"prog": "PROG",
		"fugr": "FUGR",
		"func": "FUNC",
		"ddls": "DDLS",
		"doma": "DOMA",
		"dtel": "DTEL",
		"tabl": "TABL",
		"view": "VIEW",
		"bdef": "BDEF",
		"srvd": "SRVD",
		"srvb": "SRVB",
		"ttyp": "TTYP",
		"msag": "MSAG",
		"enqu": "ENQU",
		"shlp": "SHLP",
		"tran": "TRAN",
		"devc": "DEVC",
	}

	if len(parts) >= 2 {
		if t, ok := typeMap[parts[1]]; ok {
			objectType = t
		}
	}

	// Check for include type (locals_def, locals_imp, testclasses, macros)
	if len(parts) >= 3 {
		switch parts[2] {
		case "locals_def", "locals_imp", "testclasses", "macros":
			includeType = parts[2]
		}
	}

	return objectType, objectName, includeType, isXML
}

// UnzipInMemory extracts all files from a ZIP archive in memory.
func UnzipInMemory(zipData []byte) ([]ABAPFile, error) {
	reader, err := zip.NewReader(bytes.NewReader(zipData), int64(len(zipData)))
	if err != nil {
		return nil, fmt.Errorf("failed to open ZIP: %w", err)
	}

	var files []ABAPFile

	for _, f := range reader.File {
		// Skip directories
		if f.FileInfo().IsDir() {
			continue
		}

		// Skip non-ABAP files
		filename := filepath.Base(f.Name)
		if !isAbapGitFile(filename) {
			continue
		}

		// Read file content
		rc, err := f.Open()
		if err != nil {
			return nil, fmt.Errorf("failed to open %s: %w", f.Name, err)
		}

		content, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			return nil, fmt.Errorf("failed to read %s: %w", f.Name, err)
		}

		// Parse filename
		objectType, objectName, includeType, isXML := ParseAbapGitFilename(filename)

		files = append(files, ABAPFile{
			Path:        f.Name,
			Filename:    filename,
			ObjectType:  objectType,
			ObjectName:  objectName,
			IncludeType: includeType,
			IsXML:       isXML,
			Content:     string(content),
		})
	}

	return files, nil
}

// isAbapGitFile checks if filename is an abapGit source or metadata file.
func isAbapGitFile(filename string) bool {
	// Skip root-level .abapgit.xml
	if filename == ".abapgit.xml" {
		return false
	}

	extensions := []string{
		".abap",
		".asddls",
		".asbdef",
		".srvdsrv",
		".xml",
	}

	for _, ext := range extensions {
		if strings.HasSuffix(filename, ext) {
			return true
		}
	}
	return false
}

// GroupByObject groups files by object name for deployment.
// Returns map of objectName -> []ABAPFile (main + includes + xml).
func GroupByObject(files []ABAPFile) map[string][]ABAPFile {
	groups := make(map[string][]ABAPFile)
	for _, f := range files {
		key := f.ObjectType + "/" + f.ObjectName
		groups[key] = append(groups[key], f)
	}
	return groups
}

// ExtractDescription extracts object description from XML metadata.
func ExtractDescription(xmlContent string) string {
	// Simple regex to extract description
	// <DESCRIPT>Some description</DESCRIPT>
	re := regexp.MustCompile(`<DESCRIPT>([^<]+)</DESCRIPT>`)
	matches := re.FindStringSubmatch(xmlContent)
	if len(matches) >= 2 {
		return matches[1]
	}
	return ""
}

// DeploymentPlan represents the plan for deploying a dependency.
type DeploymentPlan struct {
	Dependency   string
	Package      string
	TotalFiles   int
	TotalObjects int
	Objects      []DeploymentObject
}

// DeploymentObject represents a single object to deploy.
type DeploymentObject struct {
	Type        string
	Name        string
	Description string
	MainSource  string
	Includes    map[string]string // includeType -> source
	XMLMetadata string
}

// CreateDeploymentPlan creates a deployment plan from parsed files.
func CreateDeploymentPlan(depName, packageName string, files []ABAPFile) *DeploymentPlan {
	sorted := DeploymentOrder(files)
	groups := GroupByObject(sorted)

	plan := &DeploymentPlan{
		Dependency:   depName,
		Package:      packageName,
		TotalFiles:   len(files),
		TotalObjects: len(groups),
	}

	// Track which objects we've added
	added := make(map[string]bool)

	for _, f := range sorted {
		key := f.ObjectType + "/" + f.ObjectName
		if added[key] {
			continue
		}
		added[key] = true

		objFiles := groups[key]
		obj := DeploymentObject{
			Type:     f.ObjectType,
			Name:     f.ObjectName,
			Includes: make(map[string]string),
		}

		for _, of := range objFiles {
			if of.IsXML {
				obj.XMLMetadata = of.Content
				obj.Description = ExtractDescription(of.Content)
			} else if of.IncludeType == "" {
				obj.MainSource = of.Content
			} else {
				obj.Includes[of.IncludeType] = of.Content
			}
		}

		plan.Objects = append(plan.Objects, obj)
	}

	return plan
}

// IsAbapGitDeveloperVersion reports whether files are abapGit's developer
// version: they carry its repository service class, which the standalone
// program has only as a local class.
func IsAbapGitDeveloperVersion(files []ABAPFile) bool {
	for _, f := range files {
		if f.ObjectType == "CLAS" && strings.EqualFold(f.ObjectName, "ZCL_ABAPGIT_REPO_SRV") {
			return true
		}
	}
	return false
}
