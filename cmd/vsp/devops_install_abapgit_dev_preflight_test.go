package main

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/oisee/vibing-steampunk/embedded/deps"
	"github.com/oisee/vibing-steampunk/pkg/adt"
)

func mustDevZip(t *testing.T) []byte {
	t.Helper()
	z, err := deps.RequireDependencyZIP("abapgit-dev")
	if err != nil {
		t.Fatal(err)
	}
	return z
}

// repoXML is ZABAPGIT-DATA_STR as abapGit writes it: a utf-16 declaration
// over UTF-8 text. offline nil leaves the OFFLINE element out.
func repoXML(pkg string, offline *string) string {
	off := ""
	if offline != nil {
		off = "<OFFLINE>" + *offline + "</OFFLINE>"
	}
	return `<?xml version="1.0" encoding="utf-16"?><asx:abap xmlns:asx="http://www.sap.com/abapxml" version="1.0"><asx:values><REPO>` +
		`<URL>https://git.example.local/demo.git</URL><BRANCH_NAME>refs/heads/main</BRANCH_NAME><PACKAGE>` + pkg + `</PACKAGE>` +
		off + `<DOT_ABAPGIT><MASTER_LANGUAGE>E</MASTER_LANGUAGE></DOT_ABAPGIT></REPO></asx:values></asx:abap>`
}

func strp(s string) *string { return &s }

// ignoreSubLocalXML is the current abapGit layout: IGNORE_SUBPACKAGES under
// LOCAL_SETTINGS.
func ignoreSubLocalXML(pkg string) string {
	return strings.Replace(repoXML(pkg, strp("X")), "</OFFLINE>", "</OFFLINE><LOCAL_SETTINGS><DISPLAY_NAME/><IGNORE_SUBPACKAGES>X</IGNORE_SUBPACKAGES></LOCAL_SETTINGS>", 1)
}

func TestParseAbapGitRepoIgnoreSubpackagesUnderLocalSettings(t *testing.T) {
	r, err := parseAbapGitRepo("1", ignoreSubLocalXML("$ZDEMO"))
	if err != nil || !r.IgnoreSub {
		t.Fatalf("LOCAL_SETTINGS/IGNORE_SUBPACKAGES not read: %+v, %v", r, err)
	}
	r, err = parseAbapGitRepo("2", strings.Replace(repoXML("$ZDEMO", strp("X")), "</OFFLINE>", "</OFFLINE><LOCAL_SETTINGS><IGNORE_SUBPACKAGES/></LOCAL_SETTINGS>", 1))
	if err != nil || r.IgnoreSub {
		t.Fatalf("empty LOCAL_SETTINGS/IGNORE_SUBPACKAGES read as set: %+v, %v", r, err)
	}
}

// ignoreSubXML is repoXML of an offline repository with IGNORE_SUBPACKAGES set.
func ignoreSubXML(pkg string) string {
	return strings.Replace(repoXML(pkg, strp("X")), "</OFFLINE>", "</OFFLINE><IGNORE_SUBPACKAGES>X</IGNORE_SUBPACKAGES>", 1)
}

func TestParseAbapGitRepo(t *testing.T) {
	cases := []struct {
		name, data string
		pkg        string
		offline    bool
		bad        bool
	}{
		{"offline X", repoXML("$ZDEMO", strp("X")), "$ZDEMO", true, false},
		{"BOM", "\uFEFF" + repoXML("$ZDEMO", strp("X")), "$ZDEMO", true, false},
		{"online, empty OFFLINE", repoXML("$ZDEMO", strp("")), "$ZDEMO", false, false},
		{"online, no OFFLINE", repoXML("$ZDEMO", nil), "$ZDEMO", false, false},
		{"lower-case package", repoXML("$zdemo_sub", strp("X")), "$ZDEMO_SUB", true, false},
		{"garbage", "<asx:abap><asx:values><REPO>", "", false, true},
		{"not XML", "PACKAGE=$ZDEMO", "", false, true},
		{"no REPO", `<?xml version="1.0" encoding="utf-16"?><asx:abap xmlns:asx="http://www.sap.com/abapxml"><asx:values/></asx:abap>`, "", false, true},
		{"ignore subpackages", ignoreSubXML("$ZDEMO"), "$ZDEMO", true, false},
		{"no PACKAGE", strings.Replace(repoXML("", strp("X")), "<PACKAGE></PACKAGE>", "", 1), "", false, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r, err := parseAbapGitRepo(" K1 ", c.data)
			if (err != nil) != c.bad {
				t.Fatalf("err = %v, want bad=%v", err, c.bad)
			}
			if c.bad {
				return
			}
			if r.Package != c.pkg || r.Offline != c.offline || r.Key != "K1" || r.URL != "https://git.example.local/demo.git" {
				t.Fatalf("got %+v", r)
			}
		})
	}
}

// fakeSAP answers the reads of the preflight and the dry run by the table a
// statement reads. A nil answer is an error, as from a missing table.
type fakeSAP struct {
	repos   []string          // DATA_STR of the REPO rows
	reposOK bool              // false: the ZABAPGIT read fails
	parents map[string]string // TDEVC devclass -> parentcl
	tadir   map[string]string // "TYPE NAME" -> devclass
	seo     bool              // ZCL_ABAPGIT_REPO_SRV exists
	exist   map[string]bool   // packages TDEVC has, for the IN-list read
	// existParent is the PARENTCL the IN-list read returns for a package in
	// exist; unset means the target, $ZDEMO.
	existParent map[string]string
	existKO     bool // the TDEVC IN-list read fails

	mu      sync.Mutex
	queries []string
}

func (f *fakeSAP) query(_ context.Context, sql string, _ int) (*adt.TableContentsResult, error) {
	f.mu.Lock()
	f.queries = append(f.queries, sql)
	f.mu.Unlock()
	cols, err := f.answer(sql)
	if err != nil {
		return nil, err
	}
	res := &adt.TableContentsResult{}
	n := 0
	for _, c := range cols {
		n = max(n, len(c.data))
	}
	for i := 0; i < n; i++ {
		row := map[string]interface{}{}
		for _, c := range cols {
			row[c.name] = c.data[i]
		}
		res.Rows = append(res.Rows, row)
	}
	return res, nil
}

type fakeCol struct {
	name string
	data []string
}

var quotedRe = func(sql string) []string {
	var out []string
	for i, p := range strings.Split(sql, "'") {
		if i%2 == 1 {
			out = append(out, p)
		}
	}
	return out
}

func (f *fakeSAP) answer(sql string) ([]fakeCol, error) {
	low := strings.ToLower(strings.Join(strings.Fields(sql), " "))
	lits := quotedRe(sql)
	switch {
	case strings.Contains(low, "from zabapgit"):
		if !f.reposOK {
			return nil, errors.New(`table "ZABAPGIT" is unknown`)
		}
		var types, keys []string
		for i := range f.repos {
			types = append(types, "REPO")
			keys = append(keys, fmt.Sprintf("00000000000%d", i+1))
		}
		return []fakeCol{{"TYPE", types}, {"VALUE", keys}, {"DATA_STR", f.repos}}, nil
	case strings.Contains(low, "from seoclass"):
		if f.seo {
			return []fakeCol{{"CLSNAME", []string{"ZCL_ABAPGIT_REPO_SRV"}}}, nil
		}
		return []fakeCol{{"CLSNAME", nil}}, nil
	case strings.Contains(low, "from tdevc") && strings.Contains(low, "devclass in"):
		if f.existKO {
			return nil, errors.New("TDEVC not readable")
		}
		var found, parents []string
		for _, l := range lits {
			if f.exist[l] {
				found = append(found, l)
				parent, ok := f.existParent[l]
				if !ok {
					parent = "$ZDEMO"
				}
				parents = append(parents, parent)
			}
		}
		return []fakeCol{{"DEVCLASS", found}, {"PARENTCL", parents}}, nil
	case strings.Contains(low, "from tdevc"):
		if p, ok := f.parents[lits[0]]; ok {
			return []fakeCol{{"PARENTCL", []string{p}}}, nil
		}
		if f.exist[lits[0]] {
			if f.existKO {
				return nil, errors.New("TDEVC not readable")
			}
			parent, ok := f.existParent[lits[0]]
			if !ok {
				parent = "$ZDEMO"
			}
			return []fakeCol{{"PARENTCL", []string{parent}}}, nil
		}
		return []fakeCol{{"PARENTCL", nil}}, nil
	case strings.Contains(low, "from tadir") && strings.Contains(low, "obj_name in"):
		var objs, names, pkgs []string
		for _, n := range lits[1:] {
			for k, pkg := range f.tadir {
				if typ, name, _ := strings.Cut(k, " "); name == n {
					objs, names, pkgs = append(objs, typ), append(names, name), append(pkgs, pkg)
				}
			}
		}
		return []fakeCol{{"OBJECT", objs}, {"OBJ_NAME", names}, {"DEVCLASS", pkgs}}, nil
	case strings.Contains(low, "from tadir"):
		if pkg, ok := f.tadir[lits[1]+" "+lits[2]]; ok {
			return []fakeCol{{"DEVCLASS", []string{pkg}}}, nil
		}
		return []fakeCol{{"DEVCLASS", nil}}, nil
	}
	return nil, fmt.Errorf("fake SAP: unexpected statement %s", sql)
}

var demoDestinations = []string{"$ZDEMO", "$ZDEMO_UI", "$ZDEMO_UTIL"}

func TestPreflightAbapGitRepos(t *testing.T) {
	cases := []struct {
		name    string
		fake    *fakeSAP
		refusal string // "" when the install goes on
	}{
		{"no repositories", &fakeSAP{reposOK: true}, ""},
		{"ZABAPGIT missing", &fakeSAP{reposOK: false}, ""},
		{"offline on the target is reused", &fakeSAP{reposOK: true, repos: []string{repoXML("$ZDEMO", strp("X"))}}, ""},
		{"online on the target", &fakeSAP{reposOK: true, repos: []string{repoXML("$ZDEMO", strp(""))}}, "$ZDEMO has an online repository"},
		{"online on the target, no OFFLINE", &fakeSAP{reposOK: true, repos: []string{repoXML("$ZDEMO", nil)}}, "$ZDEMO has an online repository"},
		{"offline on a subpackage", &fakeSAP{reposOK: true, repos: []string{repoXML("$ZDEMO_UI", strp("X"))}, exist: map[string]bool{"$ZDEMO_UI": true, "$ZDEMO_UTIL": true}}, "$ZDEMO_UI, a subpackage of $ZDEMO"},
		{"online on a subpackage", &fakeSAP{reposOK: true, repos: []string{repoXML("$ZDEMO_UTIL", nil)}, exist: map[string]bool{"$ZDEMO_UI": true, "$ZDEMO_UTIL": true}}, "$ZDEMO_UTIL, a subpackage"},
		// An offline repository on the target decides alone, as in abapGit:
		// a child repository next to it is no refusal.
		{"offline target repository next to a child repository", &fakeSAP{reposOK: true,
			repos: []string{ignoreSubXML("$ZDEMO"), repoXML("$ZDEMO_CUSTOM", strp("X"))},
			exist: map[string]bool{"$ZDEMO_CUSTOM": true}}, ""},
		// abapGit refuses a repository on any package below the target, also
		// one the zip doesn't name.
		{"repository on a child the zip lacks", &fakeSAP{reposOK: true, repos: []string{repoXML("$ZDEMO_CUSTOM", strp("X"))},
			exist: map[string]bool{"$ZDEMO_CUSTOM": true}}, "$ZDEMO_CUSTOM, a subpackage of $ZDEMO"},
		{"repository two levels down", &fakeSAP{reposOK: true, repos: []string{repoXML("$ZDEMO_A_B", strp("X"))},
			parents: map[string]string{"$ZDEMO_A_B": "$ZDEMO_A", "$ZDEMO_A": "$ZDEMO"}}, "$ZDEMO_A_B, a subpackage of $ZDEMO"},
		// abapGit only writes into an existing package under the target; one of
		// the same name under another parent is not a conflict.
		{"same-named package under another parent", &fakeSAP{reposOK: true, repos: []string{repoXML("$ZDEMO_UI", strp("X"))},
			exist: map[string]bool{"$ZDEMO_UI": true}, existParent: map[string]string{"$ZDEMO_UI": "$ZOTHER"}}, ""},
		// abapGit skips a repository whose package is gone.
		{"on a subpackage that no longer exists", &fakeSAP{reposOK: true, repos: []string{repoXML("$ZDEMO_UI", strp("X"))},
			exist: map[string]bool{"$ZDEMO_UTIL": true}}, ""},
		{"subpackages not readable", &fakeSAP{reposOK: true, repos: []string{repoXML("$ZDEMO_UI", strp("X"))}, existKO: true}, ""},
		{"on a parent that ignores subpackages", &fakeSAP{reposOK: true, repos: []string{ignoreSubXML("$ZTOP")},
			parents: map[string]string{"$ZDEMO": "$ZTOP"}}, ""},
		{"ignoring parent above a refusing one", &fakeSAP{reposOK: true, repos: []string{ignoreSubXML("$ZTOP"), repoXML("$ZMID", nil)},
			parents: map[string]string{"$ZDEMO": "$ZMID", "$ZMID": "$ZTOP"}}, "belongs to the repository on $ZMID"},
		{"on the parent", &fakeSAP{reposOK: true, repos: []string{repoXML("$ZTOP", strp("X"))},
			parents: map[string]string{"$ZDEMO": "$ZMID", "$ZMID": "$ZTOP", "$ZTOP": ""}}, "$ZDEMO belongs to the repository on $ZTOP"},
		{"unrelated package", &fakeSAP{reposOK: true, repos: []string{repoXML("$ZOTHER", nil)},
			parents: map[string]string{"$ZDEMO": "$ZMID"}}, ""},
		{"garbage row skipped", &fakeSAP{reposOK: true, repos: []string{"<REPO>", repoXML("$ZDEMO", nil)}}, "$ZDEMO has an online repository"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := preflightAbapGitRepos(context.Background(), c.fake.query, demoDestinations)
			if c.refusal == "" {
				if err != nil {
					t.Fatalf("refused: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), c.refusal) {
				t.Fatalf("want a refusal %q, got %v", c.refusal, err)
			}
		})
	}
}

// The parent walk stops after 10 levels, at a cycle and where the target does
// not exist yet.
func TestPackageParents(t *testing.T) {
	chain := map[string]string{}
	prev := "$ZDEMO"
	for i := 0; i < 15; i++ {
		next := fmt.Sprintf("$ZP%02d", i)
		chain[prev], prev = next, next
	}
	f := &fakeSAP{parents: chain}
	parents, err := packageParents(context.Background(), f.query, "$ZDEMO")
	if err == nil || len(parents) != 10 || len(f.queries) != 10 {
		t.Fatalf("parents %v, %d queries, err %v; want 10, 10 and an error for the cut-off walk", parents, len(f.queries), err)
	}
	f = &fakeSAP{parents: map[string]string{"$ZDEMO": "$ZA", "$ZA": ""}}
	if parents, err := packageParents(context.Background(), f.query, "$ZDEMO"); err != nil || len(parents) != 1 {
		t.Fatalf("short walk: %v, %v", parents, err)
	}
	f = &fakeSAP{parents: map[string]string{"$ZDEMO": "$ZA", "$ZA": "$ZDEMO"}}
	if parents, _ := packageParents(context.Background(), f.query, "$ZDEMO"); len(parents) != 1 {
		t.Fatalf("cycle: %v", parents)
	}
	f = &fakeSAP{}
	if parents, _ := packageParents(context.Background(), f.query, "$ZDEMO"); len(parents) != 0 || len(f.queries) != 1 {
		t.Fatalf("missing target: %v after %d queries", parents, len(f.queries))
	}
}

// A full page of REPO rows or a cut-off parent walk is no clean answer: the
// preflight warns and leaves the decision to the injector.
func TestPreflightAbapGitReposWarnsOnPartialReads(t *testing.T) {
	many := make([]string, repoRowLimit)
	for i := range many {
		many[i] = repoXML(fmt.Sprintf("$ZOTHER%d", i), nil)
	}
	chain := map[string]string{}
	prev := "$ZDEMO"
	for i := 0; i < 15; i++ {
		next := fmt.Sprintf("$ZP%02d", i)
		chain[prev], prev = next, next
	}
	cases := []struct {
		name, warning string
		fake          *fakeSAP
	}{
		{"full page of repositories", "not all read", &fakeSAP{reposOK: true, repos: many}},
		{"parent walk cut off", "more than 10 levels", &fakeSAP{reposOK: true, repos: []string{repoXML("$ZOTHER", nil)}, parents: chain}},
		{"subpackages not readable", "parents of $ZDEMO_UI not read", &fakeSAP{reposOK: true, repos: []string{repoXML("$ZDEMO_UI", nil)}, exist: map[string]bool{"$ZDEMO_UI": true}, existKO: true}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var err error
			out := captureStderr(t, func() {
				err = preflightAbapGitRepos(context.Background(), c.fake.query, demoDestinations)
			})
			if err != nil {
				t.Fatalf("refused: %v", err)
			}
			if !strings.Contains(out, "Warning:") || !strings.Contains(out, c.warning) {
				t.Fatalf("want a warning %q, got:\n%s", c.warning, out)
			}
		})
	}
	if _, complete, _ := readAbapGitRepos(context.Background(), (&fakeSAP{reposOK: true, repos: many[:repoRowLimit-1]}).query); !complete {
		t.Fatal("a page short of the limit read as incomplete")
	}
	asked := 0
	_, _, _ = readAbapGitRepos(context.Background(), func(ctx context.Context, sql string, n int) (*adt.TableContentsResult, error) {
		asked = n
		return (&fakeSAP{reposOK: true}).query(ctx, sql, n)
	})
	if asked < 5000 {
		t.Fatalf("the REPO read asks for %d rows; a system may have thousands of repositories", asked)
	}
}

// fakeADT is the HTTP side of fakeSAP: data preview statements are answered,
// everything else is refused and recorded as a write.
func fakeADT(f *fakeSAP, writes *[]string, mu *sync.Mutex) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-CSRF-Token", "TOKEN")
		if r.Method == http.MethodPost && r.URL.Path == "/sap/bc/adt/datapreview/freestyle" {
			body, _ := io.ReadAll(r.Body)
			if !strings.HasPrefix(strings.ToUpper(strings.TrimSpace(string(body))), "SELECT") {
				mu.Lock()
				*writes = append(*writes, "freestyle "+string(body))
				mu.Unlock()
				http.Error(w, "fake ADT: not a SELECT", http.StatusBadRequest)
				return
			}
			cols, err := f.answer(string(body))
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			_, _ = io.WriteString(w, previewXML(cols))
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			mu.Lock()
			*writes = append(*writes, r.Method+" "+r.URL.Path)
			mu.Unlock()
		}
		http.Error(w, "fake ADT rejects this", http.StatusServiceUnavailable)
	}
}

func previewXML(cols []fakeCol) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="utf-8"?><dataPreview:tableData xmlns:dataPreview="http://www.sap.com/adt/dataPreview">`)
	for _, c := range cols {
		b.WriteString(`<dataPreview:columns><dataPreview:metadata dataPreview:name="` + c.name + `" dataPreview:type="C" dataPreview:length="30"/><dataPreview:dataSet>`)
		for _, d := range c.data {
			b.WriteString(`<dataPreview:data>`)
			_ = xml.EscapeText(&b, []byte(d))
			b.WriteString(`</dataPreview:data>`)
		}
		b.WriteString(`</dataPreview:dataSet></dataPreview:columns>`)
	}
	b.WriteString(`</dataPreview:tableData>`)
	return b.String()
}

// An online repository on the target is refused before the injector is
// written: nothing but reads reaches SAP.
func TestInstallAbapGitDevRefusesAnOnlineRepositoryBeforeWriting(t *testing.T) {
	for name, c := range map[string]struct {
		fake    *fakeSAP
		refusal string
	}{
		"online on the target": {&fakeSAP{reposOK: true, repos: []string{repoXML("$ZDEMO", nil)}}, "$ZDEMO has an online repository"},
		"offline on a subpackage": {&fakeSAP{reposOK: true, repos: []string{repoXML("$ZDEMO_UI", strp("X"))},
			exist: map[string]bool{"$ZDEMO_UI": true}}, "$ZDEMO_UI, a subpackage"},
		"on a parent": {&fakeSAP{reposOK: true, repos: []string{repoXML("$ZTOP", strp("X"))},
			parents: map[string]string{"$ZDEMO": "$ZTOP"}}, "belongs to the repository on $ZTOP"},
	} {
		t.Run(name, func(t *testing.T) {
			var mu sync.Mutex
			var writes []string
			_, err := runEnvOnlyCLIWith(t, fakeADT(c.fake, &writes, &mu), nil,
				"install", "abapgit", "--edition", "dev", "--package", "$ZDEMO")
			if err == nil || !strings.Contains(err.Error(), c.refusal) {
				t.Fatalf("want a refusal %q, got %v", c.refusal, err)
			}
			if len(writes) != 0 {
				t.Fatalf("writes reached SAP before the refusal: %v", writes)
			}
		})
	}
}

// A ZABAPGIT that cannot be read is only a warning: the install goes on to
// write the injector (which the fake then refuses).
func TestInstallAbapGitDevGoesOnWhenRepositoriesAreUnreadable(t *testing.T) {
	var mu sync.Mutex
	var writes []string
	f := &fakeSAP{reposOK: false}
	var err error
	out := captureStderr(t, func() {
		_, err = runEnvOnlyCLIWith(t, fakeADT(f, &writes, &mu), nil,
			"install", "abapgit", "--edition", "dev", "--package", "$ZDEMO")
	})
	// The writer's first step reads the program, which the fake refuses.
	if err == nil || !strings.Contains(err.Error(), "writing ZABAPGIT_INJECT") {
		t.Fatalf("want the install to go on to writing the injector, got %v", err)
	}
	if !strings.Contains(out, "Warning: abapGit repositories not read") {
		t.Fatalf("no warning in:\n%s", out)
	}
}

// The dry run reads what SAP has and writes nothing.
func TestInstallAbapGitDevDryRunOnlyReads(t *testing.T) {
	var mu sync.Mutex
	var writes []string
	f := &fakeSAP{
		reposOK: true,
		repos:   []string{repoXML("$ZDEMO", nil)},
		tadir: map[string]string{
			"TABL ZABAPGIT":           "$TMP",
			"INTF ZIF_APACK_MANIFEST": "$ZDEMO_OLD",
			"CLAS ZCL_ABAPGIT_REPO":   "$ZDEMO_OLD",
			"INTF ZIF_ABAPGIT_REPO":   "$ZDEMO_CORE",
			"PROG ZCL_ABAPGIT_REPO":   "$ZDEMO_OLD", // same name, other type: not counted
		},
	}
	var err error
	out := captureStderr(t, func() {
		_, err = runEnvOnlyCLIWith(t, fakeADT(f, &writes, &mu), nil,
			"install", "abapgit", "--edition", "dev", "--package", "$ZDEMO", "--dry-run")
	})
	if err != nil {
		t.Fatalf("dry run failed: %v\n%s", err, out)
	}
	if len(writes) != 0 {
		t.Fatalf("the dry run sent writes: %v", writes)
	}
	for _, want := range []string{
		"target package:   $ZDEMO",
		"abapGit installed: no",
		"repository on the target: online repository",
		"REFUSED: $ZDEMO has an online repository",
		"ZABAPGIT:          exists in $TMP",
		"ZIF_APACK_MANIFEST: exists in $ZDEMO_OLD",
		"in 2 packages ($ZDEMO_CORE, $ZDEMO_OLD)",
		"Dry run - no changes made.",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if !strings.Contains(out, "zip objects in TADIR: 2 of ") {
		t.Errorf("want 2 zip objects counted in:\n%s", out)
	}
}

func TestZipObjects(t *testing.T) {
	data := repackZip(t, mustDevZip(t))
	objs, err := zipObjects(data)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[zipObject]bool{}
	for _, o := range objs {
		if o.Type == "DEVC" || seen[o] {
			t.Fatalf("unexpected %v", o)
		}
		seen[o] = true
	}
	if !seen[zipObject{"CLAS", "ZCL_ABAPGIT_REPO"}] || len(objs) < 500 {
		t.Fatalf("%d objects, ZCL_ABAPGIT_REPO missing or too few", len(objs))
	}
}
