package adt

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestListAbapGitRepos(t *testing.T) {
	const feed = `<?xml version="1.0" encoding="utf-8"?><abapgitrepo:repositories xmlns:abapgitrepo="http://www.sap.com/adt/abapgit/repositories">` +
		`<atom:link rel="http://www.sap.com/adt/abapgit/relations/folderlogic" xmlns:atom="http://www.w3.org/2005/Atom"/>` +
		`<abapgitrepo:repository><abapgitrepo:key>000000000001</abapgitrepo:key><abapgitrepo:package>$ZDEMO</abapgitrepo:package>` +
		`<abapgitrepo:url>https://someone:secret@github.com/example/demo.git</abapgitrepo:url><abapgitrepo:branchName>refs/heads/main</abapgitrepo:branchName>` +
		`<abapgitrepo:createdBy>TESTUSER</abapgitrepo:createdBy><abapgitrepo:createdAt>20260101120000.123456</abapgitrepo:createdAt>` +
		`<abapgitrepo:deserializedBy>TESTUSER</abapgitrepo:deserializedBy><abapgitrepo:deserializedAt>20260101120500.123456</abapgitrepo:deserializedAt>` +
		`<abapgitrepo:status>E</abapgitrepo:status><abapgitrepo:statusText>Pushed with errors</abapgitrepo:statusText></abapgitrepo:repository>` +
		`<abapgitrepo:repository><abapgitrepo:key>000000000002</abapgitrepo:key><abapgitrepo:package>$ZDEMO_LINKED</abapgitrepo:package>` +
		`<abapgitrepo:url>https://github.com/example/linked</abapgitrepo:url><abapgitrepo:deserializedBy/><abapgitrepo:deserializedAt>0.0</abapgitrepo:deserializedAt></abapgitrepo:repository>` +
		`</abapgitrepo:repositories>`
	client := newStubbedClient(t, &adtRecorder{}, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/sap/bc/adt/abapgit/repos" || r.Header.Get("Accept") != "application/abapgit.adt.repos.v2+xml" {
			w.WriteHeader(http.StatusNotAcceptable)
			return
		}
		_, _ = io.WriteString(w, feed)
	})
	ctx := context.Background()

	repos, err := client.ListAbapGitRepos(ctx, "")
	if err != nil || len(repos) != 2 {
		t.Fatalf("repos = %+v, %v", repos, err)
	}
	first := repos[0]
	if first.URL != "https://github.com/example/demo.git" || first.Branch != "main" || first.StatusText != "Pushed with errors" ||
		first.PulledAt == nil || !first.PulledAt.Truncate(time.Second).Equal(time.Date(2026, 1, 1, 12, 5, 0, 0, time.UTC)) {
		t.Errorf("first repository = %+v", first)
	}
	if repos[1].PulledAt != nil {
		t.Errorf("a repository that was never pulled has a time: %v", repos[1].PulledAt)
	}
	if one, err := client.ListAbapGitRepos(ctx, "$zdemo_linked"); err != nil || len(one) != 1 || one[0].Key != "000000000002" {
		t.Errorf("one package = %+v, %v", one, err)
	}

	without := newStubbedClient(t, &adtRecorder{}, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) })
	if _, err := without.ListAbapGitRepos(ctx, ""); err == nil || !strings.Contains(err.Error(), "ADT backend") {
		t.Errorf("err = %v", err)
	}
}

func TestWithoutUserInfo(t *testing.T) {
	for raw, want := range map[string]string{
		"https://github.com/example/demo.git":             "https://github.com/example/demo.git",
		"https://user:secret@github.com/example/demo.git": "https://github.com/example/demo.git",
		"https://user:secret%zz@github.com/example/demo":  "(unreadable URL)",
	} {
		if got := withoutUserInfo(raw); got != want {
			t.Errorf("withoutUserInfo(%q) = %q, want %q", raw, got, want)
		}
	}
}
