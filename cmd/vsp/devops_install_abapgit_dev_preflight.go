package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"path"
	"sort"
	"strings"

	"github.com/oisee/vibing-steampunk/pkg/adt"
)

// sqlQuery is client.RunQuery: the reads of the preflight and the dry run go
// through it, so a test can answer them without a server.
type sqlQuery func(ctx context.Context, sql string, maxRows int) (*adt.TableContentsResult, error)

// abapGitRepo is one REPO row of abapGit's persistence table ZABAPGIT.
type abapGitRepo struct {
	Key     string
	URL     string
	Package string
	Offline bool
	// IgnoreSub is IGNORE_SUBPACKAGES: the repository leaves its
	// subpackages alone, so abapGit allows another repository below it.
	IgnoreSub bool
}

func (r abapGitRepo) describe() string {
	state := "online"
	if r.Offline {
		state = "offline"
	}
	return fmt.Sprintf("%s repository %s, key %s", state, r.URL, r.Key)
}

// parseAbapGitRepo reads the asXML abapGit keeps in ZABAPGIT-DATA_STR. The
// text may start with a BOM and declares utf-16 although it arrives as UTF-8:
// the BOM is dropped and the declared encoding ignored.
func parseAbapGitRepo(key, data string) (abapGitRepo, error) {
	data = strings.TrimPrefix(strings.TrimSpace(data), "\uFEFF")
	var doc struct {
		Values struct {
			Repo *struct {
				URL     string `xml:"URL"`
				Package string `xml:"PACKAGE"`
				Offline string `xml:"OFFLINE"`
				// Current abapGit keeps it under LOCAL_SETTINGS; older ones
				// directly under REPO. Either marks the repository.
				IgnoreSub     string `xml:"IGNORE_SUBPACKAGES"`
				LocalSettings struct {
					IgnoreSub string `xml:"IGNORE_SUBPACKAGES"`
				} `xml:"LOCAL_SETTINGS"`
			} `xml:"REPO"`
		} `xml:"values"`
	}
	dec := xml.NewDecoder(strings.NewReader(data))
	dec.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil }
	if err := dec.Decode(&doc); err != nil {
		return abapGitRepo{}, err
	}
	repo := doc.Values.Repo
	if repo == nil {
		return abapGitRepo{}, fmt.Errorf("no REPO element")
	}
	pkg := strings.ToUpper(strings.TrimSpace(repo.Package))
	if pkg == "" {
		return abapGitRepo{}, fmt.Errorf("REPO without PACKAGE")
	}
	return abapGitRepo{
		Key:     strings.TrimSpace(key),
		URL:     strings.TrimSpace(repo.URL),
		Package: pkg,
		Offline: strings.EqualFold(strings.TrimSpace(repo.Offline), "X"),
		IgnoreSub: strings.EqualFold(strings.TrimSpace(repo.IgnoreSub), "X") ||
			strings.EqualFold(strings.TrimSpace(repo.LocalSettings.IgnoreSub), "X"),
	}, nil
}

// repoRowLimit is how many REPO rows are read. A full page may not be all of
// them, so it is reported as incomplete.
const repoRowLimit = 5000

// readAbapGitRepos reads the REPO rows of ZABAPGIT; complete is false when
// the read returned a full page. A row that does not parse is skipped with a
// warning on stderr.
func readAbapGitRepos(ctx context.Context, query sqlQuery) (repos []abapGitRepo, complete bool, err error) {
	res, err := query(ctx, "SELECT type, value, data_str FROM zabapgit WHERE type = 'REPO'", repoRowLimit)
	if err != nil {
		return nil, false, err
	}
	for _, row := range res.Rows {
		key := rowString(row, "VALUE")
		repo, err := parseAbapGitRepo(key, rowString(row, "DATA_STR"))
		if err != nil {
			fmt.Fprintf(os.Stderr, "Warning: abapGit repository %s: its ZABAPGIT data does not parse (%v); skipped\n", strings.TrimSpace(key), err)
			continue
		}
		repos = append(repos, repo)
	}
	return repos, len(res.Rows) < repoRowLimit, nil
}

// parentLevels is how far packageParents walks up.
const parentLevels = 10

// packageParents walks TDEVC-PARENTCL up from pkg, at most parentLevels
// levels. It stops at an empty parent and when pkg does not exist (yet). A
// walk that is still going at the limit returns an error with what it found.
func packageParents(ctx context.Context, query sqlQuery, pkg string) ([]string, error) {
	var parents []string
	seen := map[string]bool{pkg: true}
	for i := 0; i < parentLevels; i++ {
		res, err := query(ctx, fmt.Sprintf("SELECT parentcl FROM tdevc WHERE devclass = '%s'", sqlLiteral(pkg)), 1)
		if err != nil {
			return parents, err
		}
		if len(res.Rows) == 0 {
			return parents, nil
		}
		parent := strings.ToUpper(strings.TrimSpace(rowString(res.Rows[0], "PARENTCL")))
		if parent == "" || seen[parent] {
			return parents, nil
		}
		seen[parent] = true
		parents = append(parents, parent)
		pkg = parent
	}
	return parents, fmt.Errorf("more than %d levels of parent packages", parentLevels)
}

// packageParentMap reads DEVCLASS and PARENTCL for pkgs from TDEVC in one
// query: the packages TDEVC has, each with its parent ("" for a root).
func packageParentMap(ctx context.Context, query sqlQuery, pkgs []string) (map[string]string, error) {
	parents := map[string]string{}
	if len(pkgs) == 0 {
		return parents, nil
	}
	quoted := make([]string, 0, len(pkgs))
	for _, p := range pkgs {
		quoted = append(quoted, "'"+sqlLiteral(p)+"'")
	}
	res, err := query(ctx, "SELECT devclass, parentcl FROM tdevc WHERE devclass IN ("+strings.Join(quoted, ", ")+")", len(pkgs))
	if err != nil {
		return nil, err
	}
	for _, row := range res.Rows {
		parents[strings.ToUpper(strings.TrimSpace(rowString(row, "DEVCLASS")))] =
			strings.ToUpper(strings.TrimSpace(rowString(row, "PARENTCL")))
	}
	return parents, nil
}

// descendsFrom reports whether pkg exists and its superpackage chain, as far
// as parents knows it, reaches target. A package outside the map ends the
// walk: then abapGit's folder logic would not write into it under target.
func descendsFrom(pkg, target string, parents map[string]string) bool {
	seen := map[string]bool{}
	cur := pkg
	for {
		parent, ok := parents[cur]
		if !ok || parent == "" || seen[cur] {
			return false
		}
		if parent == target {
			return true
		}
		seen[cur] = true
		cur = parent
	}
}

// checkAbapGitRepos is the injector's repository check, done before any
// write: an online repository on the target, a repository on an existing
// subpackage the import writes into (abapGit skips one whose package is
// gone or sits under another parent), or one on a parent of the target that does not ignore its
// subpackages refuses. An offline repository on the target is reused.
// existingSubs nil means unknown: no subpackage refusal.
func checkAbapGitRepos(repos []abapGitRepo, destinations, parents []string, existingSubs map[string]bool) error {
	if len(destinations) == 0 {
		return nil
	}
	target := destinations[0]
	for _, r := range repos {
		if r.Package == target && !r.Offline {
			return fmt.Errorf("install abapgit --edition dev: %s has an online repository (%s); nothing done", target, r.describe())
		}
	}
	for _, sub := range destinations[1:] {
		for _, r := range repos {
			if r.Package == sub && existingSubs[sub] {
				return fmt.Errorf("install abapgit --edition dev: %s, a subpackage the import writes into, has a repository (%s); nothing done", sub, r.describe())
			}
		}
	}
	for _, parent := range parents {
		for _, r := range repos {
			if r.Package == parent && !r.IgnoreSub {
				return fmt.Errorf("install abapgit --edition dev: %s belongs to the repository on %s (%s); nothing done", target, parent, r.describe())
			}
		}
	}
	return nil
}

// assessAbapGitRepos reads what checkAbapGitRepos needs besides the
// repositories and returns its refusal, plus what could not be read. A
// refusal stands on what was read; a gap only means the injector decides.
func assessAbapGitRepos(ctx context.Context, query sqlQuery, repos []abapGitRepo, destinations []string) (refusal error, gaps []string) {
	if len(repos) == 0 || len(destinations) == 0 {
		return nil, nil
	}
	parents, err := packageParents(ctx, query, destinations[0])
	if err != nil {
		gaps = append(gaps, fmt.Sprintf("parent packages of %s not read in full (%s)", destinations[0], oneLine(err)))
	}
	inDest := map[string]bool{}
	for _, d := range destinations[1:] {
		inDest[d] = true
	}
	var candidates []string
	seen := map[string]bool{}
	for _, r := range repos {
		if inDest[r.Package] && !seen[r.Package] {
			seen[r.Package] = true
			candidates = append(candidates, r.Package)
		}
	}
	sort.Strings(candidates)
	var existing map[string]bool
	if len(candidates) > 0 {
		// The whole destination tree, so a candidate's chain can be walked up
		// to the target through the intermediate subpackages.
		tree, err := packageParentMap(ctx, query, destinations[1:])
		if err != nil {
			gaps = append(gaps, fmt.Sprintf("subpackages %s not read (%s)", strings.Join(candidates, ", "), oneLine(err)))
		} else {
			existing = map[string]bool{}
			for _, c := range candidates {
				existing[c] = descendsFrom(c, destinations[0], tree)
			}
		}
	}
	return checkAbapGitRepos(repos, destinations, parents, existing), gaps
}

// preflightAbapGitRepos refuses the install before anything is written when
// the injector would refuse it on the SAP side. A failed or partial read is
// only a warning: ZABAPGIT is missing on a system that never had abapGit,
// free SQL may be blocked, and the injector checks again either way.
func preflightAbapGitRepos(ctx context.Context, query sqlQuery, destinations []string) error {
	repos, complete, err := readAbapGitRepos(ctx, query)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Warning: abapGit repositories not read before the install (%v); the injector checks them on SAP\n", oneLine(err))
		return nil
	}
	if !complete {
		fmt.Fprintf(os.Stderr, "Warning: %d or more abapGit repositories, not all read; the injector checks the rest on SAP\n", repoRowLimit)
	}
	refusal, gaps := assessAbapGitRepos(ctx, query, repos, destinations)
	if refusal != nil {
		return refusal
	}
	for _, g := range gaps {
		fmt.Fprintf(os.Stderr, "Warning: %s; the injector checks them on SAP\n", g)
	}
	return nil
}

// zipObject is an R3TR object of the developer version's zip.
type zipObject struct{ Type, Name string }

// zipObjects lists the objects of an abapGit zip by their file names
// (name.type.ext, with # for /). Packages (DEVC) are left out.
func zipObjects(devZip []byte) ([]zipObject, error) {
	r, err := zip.NewReader(bytes.NewReader(devZip), int64(len(devZip)))
	if err != nil {
		return nil, fmt.Errorf("developer-version zip: %w", err)
	}
	seen := map[zipObject]bool{}
	var objs []zipObject
	for _, f := range r.File {
		base := path.Base(f.Name)
		if strings.HasSuffix(f.Name, "/") || strings.HasPrefix(base, ".") {
			continue
		}
		parts := strings.Split(base, ".")
		if len(parts) < 3 {
			continue
		}
		o := zipObject{Type: strings.ToUpper(parts[1]), Name: strings.ToUpper(strings.ReplaceAll(parts[0], "#", "/"))}
		if o.Type == "DEVC" || o.Name == "" || seen[o] {
			continue
		}
		seen[o] = true
		objs = append(objs, o)
	}
	return objs, nil
}

// existingZipObjects counts the zip's objects TADIR has already and the
// packages they are in, with one IN-list query per 100 names.
func existingZipObjects(ctx context.Context, query sqlQuery, objs []zipObject) (count int, packages []string, err error) {
	want := map[zipObject]bool{}
	var names []string
	seenName := map[string]bool{}
	for _, o := range objs {
		want[o] = true
		if !seenName[o.Name] {
			seenName[o.Name] = true
			names = append(names, o.Name)
		}
	}
	pkgs := map[string]bool{}
	const chunk = 100
	for i := 0; i < len(names); i += chunk {
		end := min(i+chunk, len(names))
		quoted := make([]string, 0, end-i)
		for _, n := range names[i:end] {
			quoted = append(quoted, "'"+sqlLiteral(n)+"'")
		}
		res, qerr := query(ctx, "SELECT object, obj_name, devclass FROM tadir WHERE pgmid = 'R3TR' AND obj_name IN ("+
			strings.Join(quoted, ", ")+")", 10*chunk)
		if qerr != nil {
			return 0, nil, qerr
		}
		for _, row := range res.Rows {
			o := zipObject{
				Type: strings.ToUpper(strings.TrimSpace(rowString(row, "OBJECT"))),
				Name: strings.ToUpper(strings.TrimSpace(rowString(row, "OBJ_NAME"))),
			}
			if want[o] {
				count++
				pkgs[strings.TrimSpace(rowString(row, "DEVCLASS"))] = true
			}
		}
	}
	for p := range pkgs {
		packages = append(packages, p)
	}
	sort.Strings(packages)
	return count, packages, nil
}

func rowString(row map[string]interface{}, column string) string {
	v, ok := row[column]
	if !ok {
		v = row[strings.ToLower(column)]
	}
	if v == nil {
		return ""
	}
	return fmt.Sprint(v)
}

func sqlLiteral(s string) string { return strings.ReplaceAll(s, "'", "''") }

func oneLine(err error) string {
	return strings.Join(strings.Fields(err.Error()), " ")
}

// dryRunAbapGitDev prints what the install would find on SAP, with reads
// only: the repository check, abapGit's own objects and the zip's objects
// already in TADIR. A read that fails is reported and the plan goes on.
func dryRunAbapGitDev(ctx context.Context, client *adt.Client, devZip []byte, destinations []string, injectorPackage string) {
	out := os.Stderr
	fmt.Fprintf(out, "Plan (reads only):\n")
	fmt.Fprintf(out, "  target package:   %s\n", destinations[0])
	if len(destinations) > 1 {
		fmt.Fprintf(out, "  subpackages:      %s\n", strings.Join(destinations[1:], ", "))
	}
	fmt.Fprintf(out, "  injector package: %s\n", injectorPackage)

	res, err := client.RunQuery(ctx, "SELECT clsname FROM seoclass WHERE clsname = 'ZCL_ABAPGIT_REPO_SRV'", 1)
	switch {
	case err != nil:
		fmt.Fprintf(out, "  abapGit installed: unknown (%s)\n", oneLine(err))
	case len(res.Rows) > 0:
		fmt.Fprintf(out, "  abapGit installed: yes (ZCL_ABAPGIT_REPO_SRV exists; the install stops unless --reinstall)\n")
	default:
		fmt.Fprintf(out, "  abapGit installed: no\n")
	}

	repos, complete, err := readAbapGitRepos(ctx, client.RunQuery)
	if err != nil {
		fmt.Fprintf(out, "  repositories:     not read (%s); the injector checks them on SAP\n", oneLine(err))
	} else {
		target := "none, a new offline repository is created"
		for _, r := range repos {
			if r.Package == destinations[0] {
				target = r.describe()
			}
		}
		fmt.Fprintf(out, "  repository on the target: %s (%d repositories in ZABAPGIT)\n", target, len(repos))
		if !complete {
			fmt.Fprintf(out, "  not all repositories read (%d or more); the injector checks the rest\n", repoRowLimit)
		}
		refusal, gaps := assessAbapGitRepos(ctx, client.RunQuery, repos, destinations)
		for _, g := range gaps {
			fmt.Fprintf(out, "  %s; the injector checks them\n", g)
		}
		if refusal != nil {
			fmt.Fprintf(out, "  REFUSED: %s\n", strings.TrimPrefix(refusal.Error(), "install abapgit --edition dev: "))
		}
	}

	for _, o := range []zipObject{{"TABL", "ZABAPGIT"}, {"INTF", "ZIF_APACK_MANIFEST"}} {
		pkg, err := client.TADIRPackage(ctx, o.Type, o.Name)
		switch {
		case err != nil:
			fmt.Fprintf(out, "  %-18s unknown (%s)\n", o.Name+":", oneLine(err))
		case pkg == "":
			fmt.Fprintf(out, "  %-18s absent\n", o.Name+":")
		default:
			fmt.Fprintf(out, "  %-18s exists in %s\n", o.Name+":", pkg)
		}
	}

	objs, err := zipObjects(devZip)
	if err != nil {
		fmt.Fprintf(out, "  zip objects:      %s\n", oneLine(err))
		return
	}
	count, pkgs, err := existingZipObjects(ctx, client.RunQuery, objs)
	if err != nil {
		fmt.Fprintf(out, "  zip objects in TADIR: unknown (%s)\n", oneLine(err))
		return
	}
	fmt.Fprintf(out, "  zip objects in TADIR: %d of %d, in %d packages", count, len(objs), len(pkgs))
	if len(pkgs) > 0 && len(pkgs) <= 10 {
		fmt.Fprintf(out, " (%s)", strings.Join(pkgs, ", "))
	}
	fmt.Fprintln(out)
}
