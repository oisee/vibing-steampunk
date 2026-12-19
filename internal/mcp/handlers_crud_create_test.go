package mcp

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// --- create <TYPE> <NAME> (issue #357) ---
//
// read, edit and delete take target="CLAS ZCL_X"; create answered "No
// handler". It now resolves the type to the ADT object type and goes through
// the same handler as create OBJECT, so CreateObject's gates still apply.

type createCall struct {
	method, path, body string
}

// newCreateTestServer is a fake ADT endpoint that records every request and
// answers each with 200 and a CSRF token.
func newCreateTestServer(t *testing.T, readOnly bool) (*Server, func() []createCall) {
	t.Helper()
	var mu sync.Mutex
	var calls []createCall

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		calls = append(calls, createCall{method: r.Method, path: r.URL.Path, body: string(body)})
		mu.Unlock()
		w.Header().Set("X-CSRF-Token", "TOKEN")
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(ts.Close)

	server := NewServer(&Config{
		BaseURL:            ts.URL,
		Username:           "u",
		Password:           "p",
		Client:             "001",
		Language:           "EN",
		InsecureSkipVerify: true,
		AllowedPackages:    []string{"$TMP"},
		ReadOnly:           readOnly,
	})
	if server == nil {
		t.Fatal("NewServer returned nil")
	}
	return server, func() []createCall {
		mu.Lock()
		defer mu.Unlock()
		return append([]createCall(nil), calls...)
	}
}

func universalCreate(t *testing.T, s *Server, target string, params map[string]any) (string, bool) {
	t.Helper()
	args := map[string]any{"action": "create", "target": target}
	if params != nil {
		args["params"] = params
	}
	res, err := s.handleUniversalTool(context.Background(), newRequest(args))
	if err != nil {
		t.Fatalf("handleUniversalTool: %v", err)
	}
	return resultText(res), res.IsError
}

// TestUniversalCreateByTypeAndName: create CLAS ZCL_NEW posts a class to the
// class collection, with the name from the target.
func TestUniversalCreateByTypeAndName(t *testing.T) {
	server, trace := newCreateTestServer(t, false)

	text, isErr := universalCreate(t, server, "CLAS ZCL_NEW",
		map[string]any{"description": "New class", "package_name": "$TMP"})
	if isErr {
		t.Fatalf("create CLAS ZCL_NEW failed: %s", text)
	}
	if !strings.Contains(strings.ToLower(text), "/sap/bc/adt/oo/classes/zcl_new") {
		t.Errorf("want the class URL in the result, got: %s", text)
	}

	posted := false
	for _, c := range trace() {
		if c.method == http.MethodPost && c.path == "/sap/bc/adt/oo/classes" {
			posted = true
			if !strings.Contains(c.body, "ZCL_NEW") {
				t.Errorf("creation POST does not carry the name from the target:\n%s", c.body)
			}
		}
	}
	if !posted {
		t.Errorf("no POST to /sap/bc/adt/oo/classes; calls: %v", trace())
	}
}

// TestUniversalCreateByNameRefusedReadOnly: the read-only gate in
// CreateObject still stops a create that came in by type and name.
func TestUniversalCreateByNameRefusedReadOnly(t *testing.T) {
	server, trace := newCreateTestServer(t, true)

	text, isErr := universalCreate(t, server, "PROG ZDEMO_NEW",
		map[string]any{"description": "Demo", "package_name": "$TMP"})
	low := strings.ToLower(text)
	if !isErr || !(strings.Contains(low, "read-only") || strings.Contains(low, "safety configuration")) {
		t.Errorf("create under --read-only: want a refusal naming read-only or the safety configuration, got: %s", text)
	}
	for i, c := range trace() {
		if c.method == http.MethodPost {
			t.Errorf("--read-only let a create through: [%d] %s %s", i, c.method, c.path)
		}
	}
}

// TestUniversalCreateByNameRespectsAllowedPackages: a package outside
// --allowed-packages is refused before anything is posted.
func TestUniversalCreateByNameRespectsAllowedPackages(t *testing.T) {
	server, trace := newCreateTestServer(t, false)

	text, isErr := universalCreate(t, server, "CLAS ZCL_NEW",
		map[string]any{"description": "New class", "package_name": "ZSOMEONE_ELSE"})
	if !isErr {
		t.Errorf("create into a package outside --allowed-packages succeeded: %s", text)
	}
	for i, c := range trace() {
		if c.method == http.MethodPost && strings.HasPrefix(c.path, "/sap/bc/adt/oo/classes") {
			t.Errorf("a create outside --allowed-packages reached SAP: [%d] %s %s", i, c.method, c.path)
		}
	}
}

// TestCreateNameTypesLineMatchesMap: the help line lists exactly the types
// createNameTypes routes, so help cannot advertise one that is not routed.
func TestCreateNameTypesLineMatchesMap(t *testing.T) {
	listed := strings.Split(createNameTypesLine, ", ")
	if len(listed) != len(createNameTypes) {
		t.Errorf("createNameTypesLine lists %d types, createNameTypes has %d", len(listed), len(createNameTypes))
	}
	for _, typ := range listed {
		if _, ok := createNameTypes[typ]; !ok {
			t.Errorf("createNameTypesLine lists %s, which createNameTypes does not route", typ)
		}
	}
}

func TestCreateByNameArgs(t *testing.T) {
	t.Run("unknown type falls through", func(t *testing.T) {
		if _, ok, errText := createByNameArgs("ZZZZ", "ZX", nil); ok || errText != "" {
			t.Errorf("ZZZZ: want ok=false and no error, got ok=%v err=%q", ok, errText)
		}
	})
	t.Run("type without a name falls through", func(t *testing.T) {
		if _, ok, errText := createByNameArgs("CLAS", "", nil); ok || errText != "" {
			t.Errorf("CLAS with no name: want ok=false and no error, got ok=%v err=%q", ok, errText)
		}
	})
	t.Run("bad name is refused", func(t *testing.T) {
		for _, name := range []string{"ZCL_X/../OTHER.TXT", "ZCL X", "ZCL%2FX"} {
			if _, _, errText := createByNameArgs("CLAS", name, nil); errText == "" {
				t.Errorf("name %q: want a refusal", name)
			}
		}
	})
	t.Run("target sets type and name", func(t *testing.T) {
		args, ok, _ := createByNameArgs("FUNC", "ZVSP_FM", map[string]any{"parent": "ZVSP_FG", "package": "$TMP"})
		if !ok {
			t.Fatal("FUNC ZVSP_FM: want ok")
		}
		want := map[string]string{
			"object_type":  "FUGR/FF",
			"name":         "ZVSP_FM",
			"parent_name":  "ZVSP_FG",
			"package_name": "$TMP",
		}
		for k, v := range want {
			if got := getStringParam(args, k); got != v {
				t.Errorf("%s = %q, want %q", k, got, v)
			}
		}
	})
	t.Run("target type wins over params.object_type", func(t *testing.T) {
		args, _, _ := createByNameArgs("CLAS", "ZCL_X", map[string]any{"object_type": "PROG/P"})
		if got := getStringParam(args, "object_type"); got != "CLAS/OC" {
			t.Errorf("object_type = %q, want CLAS/OC: the target names a class", got)
		}
	})
	t.Run("explicit name and package_name win", func(t *testing.T) {
		args, _, _ := createByNameArgs("CLAS", "ZCL_X", map[string]any{
			"name": "ZCL_Y", "package_name": "$A", "package": "$B",
		})
		if got := getStringParam(args, "name"); got != "ZCL_Y" {
			t.Errorf("name = %q, want the explicit ZCL_Y", got)
		}
		if got := getStringParam(args, "package_name"); got != "$A" {
			t.Errorf("package_name = %q, want the explicit $A over the package alias", got)
		}
	})
	t.Run("caller params are not modified", func(t *testing.T) {
		params := map[string]any{"package": "$TMP"}
		_, _, _ = createByNameArgs("CLAS", "ZCL_X", params)
		if len(params) != 1 {
			t.Errorf("createByNameArgs modified the caller's params: %v", params)
		}
	})
}
