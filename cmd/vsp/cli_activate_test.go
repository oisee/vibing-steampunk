package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
)

// vsp source activate goes through the same gates as a source write: a
// read-only system refuses it before anything is sent, and an allowed-package
// list refuses an object outside it before the activation is sent. The
// unrestricted run is the control that shows the fake server would see an
// activation if one were sent.
func TestSourceActivateIsGated(t *testing.T) {
	var mu sync.Mutex
	var requests []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests = append(requests, r.Method+" "+r.URL.Path)
		mu.Unlock()
		w.Header().Set("X-CSRF-Token", "test-token")
		switch {
		case strings.Contains(r.URL.Path, "informationsystem/search"):
			_, _ = fmt.Fprint(w, `<?xml version="1.0" encoding="UTF-8"?>
<adtcore:objectReferences xmlns:adtcore="http://www.sap.com/adt/core">
  <adtcore:objectReference adtcore:uri="/sap/bc/adt/oo/classes/zcl_demo" adtcore:type="CLAS/OC" adtcore:name="ZCL_DEMO" adtcore:packageName="$ZDEMO_OTHER"/>
</adtcore:objectReferences>`)
		case strings.Contains(r.URL.Path, "/activation"):
			_, _ = fmt.Fprint(w, `<chkl:messages xmlns:chkl="http://www.sap.com/abapxml/checklist"><chkl:properties checkExecuted="true" activationExecuted="true" generationExecuted="true"/></chkl:messages>`)
		}
	}))
	t.Cleanup(srv.Close)

	tempDir := t.TempDir()
	oldDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(tempDir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(oldDir) })
	t.Setenv("HOME", tempDir)
	for _, name := range envOnlyCLIVars {
		t.Setenv(name, "")
	}
	restoreCommandFlags(t)
	oldSystemName := systemName
	t.Cleanup(func() { systemName = oldSystemName; rootCmd.SetArgs(nil) })

	activations := func() int {
		mu.Lock()
		defer mu.Unlock()
		n := 0
		for _, r := range requests {
			if strings.HasPrefix(r, "POST ") && strings.Contains(r, "/activation") {
				n++
			}
		}
		return n
	}
	run := func(readOnly bool, allowedPackages string) (int, error) {
		t.Helper()
		mu.Lock()
		requests = nil
		mu.Unlock()
		config := fmt.Sprintf(`{"default":"named","systems":{"named":{"url":%q,"user":"TESTUSER","password":"secret","read_only":%t,"allowed_packages":[%s]}}}`,
			srv.URL, readOnly, allowedPackages)
		if err := os.WriteFile(".vsp.json", []byte(config), 0600); err != nil {
			t.Fatal(err)
		}
		systemName = ""
		rootCmd.SetArgs([]string{"source", "activate", "CLAS", "ZCL_DEMO"})
		err := rootCmd.Execute()
		mu.Lock()
		n := len(requests)
		mu.Unlock()
		return n, err
	}

	if _, err := run(false, ""); err != nil || activations() != 1 {
		t.Fatalf("unrestricted activate: err=%v, activations=%d", err, activations())
	}

	n, err := run(true, "")
	if err == nil || !strings.Contains(err.Error(), "blocked by safety configuration") {
		t.Fatalf("activate on a read-only system: %v", err)
	}
	if n != 0 {
		t.Fatalf("read-only activate sent %d request(s); it must be refused before any", n)
	}

	_, err = run(false, `"$ZDEMO_ALLOWED"`)
	if err == nil || !strings.Contains(err.Error(), "$ZDEMO_OTHER") {
		t.Fatalf("activate outside the allowed packages: %v", err)
	}
	if activations() != 0 {
		t.Fatal("the package gate let the activation through")
	}
}
