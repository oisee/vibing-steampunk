package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/oisee/vibing-steampunk/pkg/adt"
	"github.com/oisee/vibing-steampunk/pkg/mcpext"
)

// These tests run the bound Env against a recording fake SAP (ADT) and a fake
// gateway that counts dials (RFC), so a refusal is shown to come from the gate
// and before anything is sent, not from a failed connection.

const gateObjectURL = "/sap/bc/adt/programs/programs/zdemo_report"

type gateExtension struct{ action mcpext.Action }

func (g gateExtension) Name() string             { return "gateext" }
func (g gateExtension) Help() string             { return "gate test" }
func (g gateExtension) Actions() []mcpext.Action { return []mcpext.Action{g.action} }

func gateAction(class mcpext.Class, op adt.OperationType) mcpext.Action {
	return mcpext.Action{Action: "read", Type: "GATEX", Class: class, Op: op,
		Handler: func(context.Context, mcpext.Env, string, map[string]any) (*mcp.CallToolResult, error) {
			return nil, nil
		}}
}

// adtGate is a server on a fake SAP and an Env bound to one action.
func adtGate(t *testing.T, cfg Config, class mcpext.Class, op adt.OperationType) (serverEnv, *fakeSAP) {
	t.Helper()
	sap := newFakeSAP(t)
	cfg.BaseURL, cfg.Username, cfg.Password, cfg.Client = sap.srv.URL, "TESTUSER", "p", "001"
	s := NewServer(&cfg)
	return serverEnv{s: s, action: gateAction(class, op), ext: "gateext"}, sap
}

func writes(reqs []sentRequest) []sentRequest {
	var out []sentRequest
	for _, r := range reqs {
		if r.Method != http.MethodGet && r.Method != http.MethodHead && !strings.EqualFold(r.CSRF, "fetch") {
			out = append(out, r)
		}
	}
	return out
}

func wantRefusal(t *testing.T, what string, err error, substr string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), substr) {
		t.Errorf("%s: want a refusal containing %q, got %v", what, substr, err)
	}
}

func TestExtensionReadEnvRefusesWrites(t *testing.T) {
	for _, req := range []mcpext.Request{
		{Method: "PUT", Path: gateObjectURL + "/source/main", ObjectURL: gateObjectURL},
		{Method: "POST", Path: gateObjectURL, ObjectURL: gateObjectURL},
		{Method: "DELETE", Path: gateObjectURL, ObjectURL: gateObjectURL},
		{Method: "POST", Path: "/sap/bc/adt/activation"},
		{Method: "POST", Path: "/sap/bc/adt/abapunit/testruns"},
	} {
		e, sap := adtGate(t, Config{}, mcpext.Read, adt.OpRead)
		_, err := e.ADT(context.Background(), req)
		wantRefusal(t, req.Method+" "+req.Path, err, "read extension action refuses")
		if got := sap.take(); len(got) != 0 {
			t.Errorf("%s %s: refused read sent %v", req.Method, req.Path, got)
		}
	}
	// The control: a read GET and an allowlisted read POST go out.
	for _, req := range []mcpext.Request{
		{Method: "GET", Path: gateObjectURL},
		{Method: "POST", Path: "/sap/bc/adt/checkruns"},
	} {
		e, sap := adtGate(t, Config{}, mcpext.Read, adt.OpRead)
		if _, err := e.ADT(context.Background(), req); err != nil {
			t.Errorf("%s %s: %v", req.Method, req.Path, err)
		}
		if got := sap.take(); len(got) == 0 {
			t.Errorf("%s %s never reached SAP", req.Method, req.Path)
		}
	}
}

func TestExtensionADTRefusesForeignPathsHeadersAndClient(t *testing.T) {
	for name, req := range map[string]mcpext.Request{
		"other ICF service": {Path: "/sap/opu/odata/x"},
		"dot-dot":           {Path: "/sap/bc/adt/../../sap/opu/odata/x"},
		"absolute URL":      {Path: "http://other.example/sap/bc/adt/x"},
		"cookie header":     {Path: gateObjectURL, Headers: map[string]string{"Cookie": "x"}},
		"auth header":       {Path: gateObjectURL, Headers: map[string]string{"Authorization": "Basic x"}},
		"sap-client":        {Path: gateObjectURL, Query: url.Values{"sap-client": {"000"}}},
		"SAP-USER":          {Path: gateObjectURL, Query: url.Values{"SAP-USER": {"X"}}},
	} {
		e, sap := adtGate(t, Config{}, mcpext.Mutate, adt.OpUpdate)
		if _, err := e.ADT(context.Background(), req); err == nil {
			t.Errorf("%s: accepted", name)
		}
		if got := sap.take(); len(got) != 0 {
			t.Errorf("%s: sent %v", name, got)
		}
	}
}

func TestExtensionMutateEnvRefusedUnderReadOnlyBeforeTheWire(t *testing.T) {
	// The router refuses a Mutate action under --read-only before its
	// handler; the Env refuses again if it is reached some other way.
	e, sap := adtGate(t, Config{ReadOnly: true}, mcpext.Mutate, adt.OpUpdate)
	_, err := e.ADT(context.Background(), mcpext.Request{Method: "PUT", Path: gateObjectURL + "/source/main", ObjectURL: gateObjectURL})
	wantRefusal(t, "ADT PUT", err, "blocked by safety configuration")
	if got := sap.take(); len(got) != 0 {
		t.Errorf("refused write sent %v", got)
	}
}

func TestExtensionADTChecksDeclaredOperation(t *testing.T) {
	e, sap := adtGate(t, Config{DisallowedOps: "U"}, mcpext.Mutate, adt.OpUpdate)
	_, err := e.ADT(context.Background(), mcpext.Request{Method: "PUT", Path: gateObjectURL + "/source/main", ObjectURL: gateObjectURL})
	wantRefusal(t, "--disallowed-ops U", err, "blocked by safety configuration")
	if got := sap.take(); len(got) != 0 {
		t.Errorf("refused write sent %v", got)
	}
	// Another op is not affected by U.
	e, _ = adtGate(t, Config{DisallowedOps: "U"}, mcpext.Mutate, adt.OpActivate)
	if _, err := e.ADT(context.Background(), mcpext.Request{Method: "POST", Path: "/sap/bc/adt/activation", ObjectURL: gateObjectURL,
		Body: []byte(`<adtcore:objectReferences xmlns:adtcore="http://www.sap.com/adt/core"><adtcore:objectReference adtcore:uri="` + gateObjectURL + `" adtcore:name="ZDEMO_REPORT"/></adtcore:objectReferences>`)}); err != nil {
		t.Errorf("activation with only U disallowed: %v", err)
	}
}

func TestExtensionPackageGate(t *testing.T) {
	put := mcpext.Request{Method: "PUT", Path: gateObjectURL + "/source/main", ObjectURL: gateObjectURL}
	cases := []struct {
		name    string
		allowed []string
		absent  bool
		op      adt.OperationType
		req     mcpext.Request
		refusal string // empty: the write goes out
	}{
		{"create outside the allowlist", []string{"ZIN"}, false, adt.OpCreate,
			mcpext.Request{Method: "POST", Path: "/sap/bc/adt/programs/programs", Package: "ZOUT", Body: createBody("ZOUT")}, "ZOUT"},
		{"create inside the allowlist", []string{"$TMP"}, false, adt.OpCreate,
			mcpext.Request{Method: "POST", Path: "/sap/bc/adt/programs/programs", Package: "$TMP", Body: createBody("$TMP")}, ""},
		{"existing object outside the allowlist", []string{"ZIN"}, false, adt.OpUpdate, put, "$TMP"},
		{"existing object inside the allowlist", []string{"$TMP"}, false, adt.OpUpdate, put, ""},
		{"no ObjectURL: unverifiable", []string{"$TMP"}, false, adt.OpUpdate,
			mcpext.Request{Method: "POST", Path: gateObjectURL + "/includes"}, "requires either ObjectURL or Package"},
		{"package not found: unverifiable", []string{"$TMP"}, true, adt.OpUpdate, put, "resolving package"},
		{"an existing object cannot claim a package", []string{"$TMP"}, false, adt.OpUpdate,
			mcpext.Request{Method: "PUT", Path: gateObjectURL + "/source/main", Package: "$TMP"}, "only accepted for a create"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e, sap := adtGate(t, Config{AllowedPackages: c.allowed}, mcpext.Mutate, c.op)
			sap.absent.Store(c.absent)
			_, err := e.ADT(context.Background(), c.req)
			got := writes(sap.take())
			if c.refusal == "" {
				if err != nil || len(got) != 1 || got[0].Method != c.req.Method {
					t.Errorf("want the write to go out: err=%v writes=%v", err, got)
				}
				return
			}
			wantRefusal(t, c.name, err, c.refusal)
			if len(got) != 0 {
				t.Errorf("refused write sent %v", got)
			}
		})
	}
}

func createBody(pkg string) []byte {
	return []byte(`<program:abapProgram xmlns:program="http://www.sap.com/adt/programs/programs" xmlns:adtcore="http://www.sap.com/adt/core" adtcore:name="ZNEW">` +
		`<adtcore:packageRef adtcore:name="` + pkg + `"/></program:abapProgram>`)
}

// An explicit Package vouches only for the object a create makes: it cannot
// carry a write to an existing object past the package gate.
func TestExtensionPackageOnlyVouchesForACreate(t *testing.T) {
	other := "/sap/bc/adt/programs/programs/zother"
	for name, c := range map[string]struct {
		req mcpext.Request
		ok  bool
	}{
		"create with a matching packageRef": {mcpext.Request{Method: "POST", Path: "/sap/bc/adt/programs/programs", Package: "$TMP", Body: createBody("$TMP")}, true},
		"DELETE a foreign object":           {mcpext.Request{Method: "DELETE", Path: other, Package: "$TMP"}, false},
		"PUT a foreign object":              {mcpext.Request{Method: "PUT", Path: other + "/source/main", Package: "$TMP"}, false},
		"LOCK a foreign object":             {mcpext.Request{Method: "POST", Path: other, Query: url.Values{"_ACTION": {"LOCK"}}, Package: "$TMP", Stateful: true}, false},
		"activate a foreign object":         {mcpext.Request{Method: "POST", Path: "/sap/bc/adt/activation", Package: "$TMP", Body: []byte(`<adtcore:objectReferences xmlns:adtcore="http://www.sap.com/adt/core"><adtcore:objectReference adtcore:uri="` + other + `"/></adtcore:objectReferences>`)}, false},
		"body in another package":           {mcpext.Request{Method: "POST", Path: "/sap/bc/adt/programs/programs", Package: "$TMP", Body: createBody("ZFOREIGN")}, false},
		"body naming no package":            {mcpext.Request{Method: "POST", Path: "/sap/bc/adt/programs/programs", Package: "$TMP", Body: []byte(`<x/>`)}, false},
		"Package and ObjectURL":             {mcpext.Request{Method: "POST", Path: "/sap/bc/adt/programs/programs", Package: "$TMP", ObjectURL: gateObjectURL, Body: createBody("$TMP")}, false},
	} {
		t.Run(name, func(t *testing.T) {
			e, sap := adtGate(t, Config{AllowedPackages: []string{"$TMP"}}, mcpext.Mutate, adt.OpCreate)
			_, err := e.ADT(context.Background(), c.req)
			got := writes(sap.take())
			if c.ok {
				if err != nil || len(got) != 1 {
					t.Errorf("want the create to go out: err=%v writes=%v", err, got)
				}
				return
			}
			if err == nil || len(got) != 0 {
				t.Errorf("want a refusal before the wire: err=%v writes=%v", err, got)
			}
		})
	}
	// Without --allowed-packages there is no package gate, but a write to an
	// existing object still has to name it.
	for _, req := range []mcpext.Request{
		{Method: "PUT", Path: other + "/source/main"},
		{Method: "DELETE", Path: other},
		{Method: "POST", Path: other, Query: url.Values{"_action": {"LOCK"}}, Stateful: true},
		{Method: "POST", Path: "/sap/bc/adt/activation", Body: []byte(`<x/>`)},
	} {
		e, sap := adtGate(t, Config{}, mcpext.Mutate, adt.OpUpdate)
		_, err := e.ADT(context.Background(), req)
		wantRefusal(t, req.Method+" "+req.Path+" without ObjectURL", err, "give its ObjectURL")
		if got := writes(sap.take()); len(got) != 0 {
			t.Errorf("%s %s: sent %v", req.Method, req.Path, got)
		}
	}
}

// The package gate judges ObjectURL, so a write must go to ObjectURL or below
// it; otherwise an allowed object's package would vouch for another one.
func TestExtensionWriteMustTargetItsObjectURL(t *testing.T) {
	other := "/sap/bc/adt/programs/programs/zother"
	act := func(uris ...string) []byte {
		var b strings.Builder
		b.WriteString(`<adtcore:objectReferences xmlns:adtcore="http://www.sap.com/adt/core">`)
		for _, u := range uris {
			b.WriteString(`<adtcore:objectReference adtcore:uri="` + u + `"/>`)
		}
		b.WriteString(`</adtcore:objectReferences>`)
		return []byte(b.String())
	}
	for name, c := range map[string]struct {
		req mcpext.Request
		ok  bool
	}{
		"source of the object":       {mcpext.Request{Method: "PUT", Path: gateObjectURL + "/source/main", ObjectURL: gateObjectURL}, true},
		"the object itself":          {mcpext.Request{Method: "DELETE", Path: gateObjectURL, ObjectURL: gateObjectURL}, true},
		"another object":             {mcpext.Request{Method: "PUT", Path: other + "/source/main", ObjectURL: gateObjectURL}, false},
		"a sibling sharing a prefix": {mcpext.Request{Method: "PUT", Path: gateObjectURL + "x/source/main", ObjectURL: gateObjectURL}, false},
		"activation of the object":   {mcpext.Request{Method: "POST", Path: "/sap/bc/adt/activation", ObjectURL: gateObjectURL, Body: act(gateObjectURL)}, true},
		"activation of another":      {mcpext.Request{Method: "POST", Path: "/sap/bc/adt/activation", ObjectURL: gateObjectURL, Body: act(gateObjectURL, other)}, false},
		"single quotes, other prefix": {mcpext.Request{Method: "POST", Path: "/sap/bc/adt/activation", ObjectURL: gateObjectURL,
			Body: []byte(`<adtcore:objectReferences xmlns:adtcore="http://www.sap.com/adt/core" xmlns:a='http://www.sap.com/adt/core'><adtcore:objectReference adtcore:uri="` + gateObjectURL + `"/><a:objectReference a:uri='` + other + `'/></adtcore:objectReferences>`)}, false},
		"uri outside the core namespace": {mcpext.Request{Method: "POST", Path: "/sap/bc/adt/activation", ObjectURL: gateObjectURL,
			Body: []byte(`<x:objectReferences xmlns:x="urn:other" xmlns:adtcore="http://www.sap.com/adt/core"><x:objectReference x:uri="` + other + `" adtcore:uri="` + gateObjectURL + `"/></x:objectReferences>`)}, false},
		"object reference without uri": {mcpext.Request{Method: "POST", Path: "/sap/bc/adt/activation", ObjectURL: gateObjectURL,
			Body: []byte(`<adtcore:objectReferences xmlns:adtcore="http://www.sap.com/adt/core"><adtcore:objectReference adtcore:uri="` + gateObjectURL + `"/><adtcore:objectReference adtcore:name="ZOTHER"/></adtcore:objectReferences>`)}, false},
		"body that does not parse": {mcpext.Request{Method: "POST", Path: "/sap/bc/adt/activation", ObjectURL: gateObjectURL,
			Body: []byte(`<adtcore:objectReference xmlns:adtcore="http://www.sap.com/adt/core" adtcore:uri="` + gateObjectURL + `"`)}, false},
		"activation naming nothing": {mcpext.Request{Method: "POST", Path: "/sap/bc/adt/activation", ObjectURL: gateObjectURL}, false},
	} {
		t.Run(name, func(t *testing.T) {
			e, sap := adtGate(t, Config{AllowedPackages: []string{"$TMP"}}, mcpext.Mutate, adt.OpUpdate)
			_, err := e.ADT(context.Background(), c.req)
			got := writes(sap.take())
			if c.ok {
				if err != nil || len(got) != 1 {
					t.Errorf("want the write to go out: err=%v writes=%v", err, got)
				}
				return
			}
			if err == nil || len(got) != 0 {
				t.Errorf("want a refusal before the wire: err=%v writes=%v", err, got)
			}
		})
	}
}

// A corrNr in the query is the write's transport: the core's transport
// checks apply to it, whatever the parameter's case.
func TestExtensionWriteTransportIsChecked(t *testing.T) {
	put := func(key, tr string) mcpext.Request {
		return mcpext.Request{Method: "PUT", Path: gateObjectURL + "/source/main", ObjectURL: gateObjectURL, Query: url.Values{key: {tr}}}
	}
	for name, c := range map[string]struct {
		cfg     Config
		req     mcpext.Request
		refusal string
	}{
		"transportable edits not allowed": {Config{}, put("corrNr", "DEVK900123"), "editing transportable objects is disabled"},
		"upper-case key":                  {Config{}, put("CORRNR", "DEVK900123"), "editing transportable objects is disabled"},
		"outside --allowed-transports":    {Config{AllowTransportableEdits: true, AllowedTransports: []string{"DEVK8*"}}, put("corrnr", "DEVK900123"), "allowed transports"},
		"two requests":                    {Config{AllowTransportableEdits: true}, mcpext.Request{Method: "PUT", Path: gateObjectURL + "/source/main", ObjectURL: gateObjectURL, Query: url.Values{"corrNr": {"DEVK900123"}, "CORRNR": {"DEVK900124"}}}, "two transport requests"},
		"allowed":                         {Config{AllowTransportableEdits: true, AllowedTransports: []string{"DEVK9*"}}, put("corrNr", "DEVK900123"), ""},
	} {
		t.Run(name, func(t *testing.T) {
			e, sap := adtGate(t, c.cfg, mcpext.Mutate, adt.OpUpdate)
			_, err := e.ADT(context.Background(), c.req)
			got := writes(sap.take())
			if c.refusal == "" {
				if err != nil || len(got) != 1 {
					t.Errorf("want the write to go out: err=%v writes=%v", err, got)
				}
				return
			}
			wantRefusal(t, name, err, c.refusal)
			if len(got) != 0 {
				t.Errorf("refused write sent %v", got)
			}
		})
	}
}

// /sap/bc/adt/cts/ is transport management: OpTransport whatever the action
// declared, so it needs --enable-transports.
func TestExtensionCTSIsATransportOperation(t *testing.T) {
	create := mcpext.Request{Method: "POST", Path: "/sap/bc/adt/cts/transportrequests"}
	list := mcpext.Request{Method: "GET", Path: "/sap/bc/adt/cts/transportrequests"}
	for name, c := range map[string]struct {
		cfg   Config
		class mcpext.Class
		op    adt.OperationType
		req   mcpext.Request
		ok    bool
	}{
		"create, transports off":      {Config{}, mcpext.Mutate, adt.OpUpdate, create, false},
		"list, transports off":        {Config{}, mcpext.Read, adt.OpRead, list, false},
		"create, transport read-only": {Config{EnableTransports: true, TransportReadOnly: true}, mcpext.Mutate, adt.OpUpdate, create, false},
		"create, transports on":       {Config{EnableTransports: true}, mcpext.Mutate, adt.OpUpdate, create, true},
		"list, transports on":         {Config{EnableTransports: true}, mcpext.Read, adt.OpRead, list, true},
	} {
		t.Run(name, func(t *testing.T) {
			e, sap := adtGate(t, c.cfg, c.class, c.op)
			_, err := e.ADT(context.Background(), c.req)
			got := sap.take()
			if c.ok {
				if err != nil || len(got) == 0 {
					t.Errorf("want it to go out: err=%v sent=%v", err, got)
				}
				return
			}
			wantRefusal(t, name, err, "transport")
			if len(got) != 0 {
				t.Errorf("refused call sent %v", got)
			}
		})
	}
}

// SAP's session material stays with the core: an extension sees only the
// content and caching headers and harmless sap-adt-* ones.
func TestExtensionResponseHeadersAreAllowlisted(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Type", "application/xml")
		h.Set("ETag", "201912121212")
		h.Set("Last-Modified", "Mon, 02 Jan 2006 15:04:05 GMT")
		h.Set("Location", "/sap/bc/adt/programs/programs/znew")
		h.Set("sap-adt-object-version", "active")
		h.Add("Set-Cookie", "SAP_SESSIONID_X=secret; path=/")
		h.Set("x-csrf-token", "TOKEN-VALUE")
		h.Set("sap-adt-csrf-token", "TOKEN-VALUE")
		h.Set("sap-adt-session-cookie", "x")
		h.Set("sap-adt-sessionid", "x")
		h.Set("www-authenticate", "Basic")
		h.Set("sap-server", "true")
		_, _ = w.Write([]byte("<x/>"))
	}))
	t.Cleanup(srv.Close)
	s := NewServer(&Config{BaseURL: srv.URL, Username: "TESTUSER", Password: "p", Client: "001"})
	e := serverEnv{s: s, action: gateAction(mcpext.Read, adt.OpRead), ext: "gateext"}
	r, err := e.ADT(context.Background(), mcpext.Request{Path: gateObjectURL})
	if err != nil {
		t.Fatal(err)
	}
	for k := range r.Headers {
		switch http.CanonicalHeaderKey(k) {
		case "Content-Type", "Content-Length", "Etag", "Last-Modified", "Location", "Sap-Adt-Object-Version":
		default:
			t.Errorf("header %s reached the extension", k)
		}
	}
	for _, k := range []string{"Content-Type", "Etag", "Last-Modified", "Location", "Sap-Adt-Object-Version"} {
		if len(r.Headers[k]) == 0 {
			t.Errorf("header %s withheld", k)
		}
	}
}

// #91: a write inside an extension's stateful lock chain must not send a
// stateless package lookup between the LOCK and the write.
func TestExtensionStatefulWriteLooksUpPackageInItsSession(t *testing.T) {
	for name, handle := range map[string]string{"with LockHandle": "FAKELOCKHANDLE", "handle only in the query": ""} {
		t.Run(name, func(t *testing.T) {
			e, sap := adtGate(t, Config{AllowedPackages: []string{"$TMP"}}, mcpext.Mutate, adt.OpUpdate)
			_, err := e.ADT(context.Background(), mcpext.Request{Method: "PUT", Path: gateObjectURL + "/source/main",
				Query: url.Values{"lockHandle": {"FAKELOCKHANDLE"}}, ObjectURL: gateObjectURL, LockHandle: handle, Stateful: true})
			if err != nil {
				t.Fatal(err)
			}
			got := sap.take()
			if len(got) < 2 {
				t.Fatalf("want the package lookup and the write, got %v", got)
			}
			for _, r := range got {
				if !strings.EqualFold(r.SessionType, "stateful") {
					t.Errorf("%s went out %q inside the lock chain", r, r.SessionType)
				}
			}
		})
	}
}

func TestExtensionDataPreviewIsFreeSQL(t *testing.T) {
	e, sap := adtGate(t, Config{BlockFreeSQL: true}, mcpext.Read, adt.OpQuery)
	_, err := e.ADT(context.Background(), mcpext.Request{Method: "POST", Path: "/sap/bc/adt/datapreview/freestyle", Body: []byte("SELECT * FROM T000")})
	wantRefusal(t, "freestyle", err, "blocked by safety configuration")
	if got := sap.take(); len(got) != 0 {
		t.Errorf("refused preview sent %v", got)
	}
}

// rfcGate is a server whose own gateway is a fake that counts dials, and an
// Env bound to one action.
func rfcGate(t *testing.T, cfg Config, class mcpext.Class, op adt.OperationType) (serverEnv, func() int64) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Chdir(t.TempDir())
	cfg.BaseURL, cfg.Username, cfg.Password, cfg.Client, cfg.Language = "http://127.0.0.1:1", "u", "p", "001", "EN"
	s := NewServer(&cfg)
	port, dials := fakeGateway(t)
	rfcParams(t, port, nil)
	return serverEnv{s: s, action: gateAction(class, op), ext: "gateext"}, dials
}

func rfcCtx(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func TestExtensionReadEnvRefusesNonReadFM(t *testing.T) {
	e, dials := rfcGate(t, Config{}, mcpext.Read, adt.OpRead)
	_, err := e.RFC(rfcCtx(t), "BAPI_USER_CHANGE", nil)
	wantRefusal(t, "BAPI_USER_CHANGE", err, "read extension action refuses RFC")
	if n := dials(); n != 0 {
		t.Errorf("refused FM dialled %d time(s)", n)
	}
	// The control: a read FM gets as far as the gateway.
	_, _ = e.RFC(rfcCtx(t), "RFC_PING", nil)
	if n := dials(); n == 0 {
		t.Error("RFC_PING never reached the gateway")
	}
}

func TestExtensionRFCReadTableOptionsIsFreeSQL(t *testing.T) {
	for _, class := range []mcpext.Class{mcpext.Read, mcpext.Execute} {
		op := adt.OpRead
		if class == mcpext.Execute {
			op = adt.OpWorkflow
		}
		e, dials := rfcGate(t, Config{BlockFreeSQL: true}, class, op)
		_, err := e.RFC(rfcCtx(t), "RFC_READ_TABLE", map[string]any{"QUERY_TABLE": "T000", "OPTIONS": []any{map[string]any{"TEXT": "MANDT = '000'"}}})
		wantRefusal(t, class.String()+" RFC_READ_TABLE OPTIONS", err, "blocked by safety configuration")
		if n := dials(); n != 0 {
			t.Errorf("%s: refused read dialled %d time(s)", class, n)
		}
		// Without OPTIONS it is not a free query.
		_, err = e.RFC(rfcCtx(t), "RFC_READ_TABLE", map[string]any{"QUERY_TABLE": "T000"})
		if err != nil && strings.Contains(err.Error(), "blocked") {
			t.Errorf("%s: RFC_READ_TABLE without OPTIONS refused: %v", class, err)
		}
	}
}

func TestExtensionRFCDeniesTransportImportsForEveryClass(t *testing.T) {
	// Transports enabled and nothing else configured: only the denylist
	// stands between the call and the gateway.
	for _, fm := range []string{"CTS_API_IMPORT_CHANGE_REQUEST", "TMS_MGR_IMPORT_TR_REQUEST", "TMS_UI_IMPORT_TR_REQUEST", "tms_tp_import", "TRINT_TP_INTERFACE"} {
		for _, a := range []struct {
			class mcpext.Class
			op    adt.OperationType
		}{{mcpext.Read, adt.OpRead}, {mcpext.Mutate, adt.OpTransport}, {mcpext.Execute, adt.OpWorkflow}} {
			e, dials := rfcGate(t, Config{EnableTransports: true}, a.class, a.op)
			_, err := e.RFC(rfcCtx(t), fm, nil)
			wantRefusal(t, a.class.String()+" "+fm, err, "never runs a transport import")
			if n := dials(); n != 0 {
				t.Errorf("%s %s dialled %d time(s)", a.class, fm, n)
			}
		}
	}
}

// Reading the import queue and adding a request to it are not imports: the
// denylist lets them through, and the ordinary class gates decide.
func TestExtensionRFCQueueReadsAndAppendsAreNotImports(t *testing.T) {
	for _, fm := range []string{"TMS_MGR_READ_IMPORT_QUEUE", "TMS_MGR_FORWARD_TR_REQUEST", "TMS_UI_APPEND_TR_REQUEST"} {
		e, dials := rfcGate(t, Config{EnableTransports: true}, mcpext.Execute, adt.OpTransport)
		_, err := e.RFC(rfcCtx(t), fm, nil)
		if err != nil && strings.Contains(err.Error(), "transport import") {
			t.Errorf("%s refused as an import: %v", fm, err)
		}
		if n := dials(); n == 0 {
			t.Errorf("%s never reached the gateway (err %v)", fm, err)
		}
		// A Read action still may not call it: not a core read FM.
		r, _ := rfcGate(t, Config{}, mcpext.Read, adt.OpRead)
		_, err = r.RFC(rfcCtx(t), fm, nil)
		wantRefusal(t, "Read "+fm, err, "not a core read function module")
	}
}

func TestExtensionRunJobRefusesImportReports(t *testing.T) {
	for _, report := range []string{"RDDIMPDP", "rddimpdp_client_000"} {
		e, dials := rfcGate(t, Config{EnableTransports: true}, mcpext.Execute, adt.OpWorkflow)
		_, err := e.RunJob(rfcCtx(t), mcpext.JobRequest{Report: report})
		wantRefusal(t, "RunJob "+report, err, "never runs a transport import")
		if n := dials(); n != 0 {
			t.Errorf("%s dialled %d time(s)", report, n)
		}
	}
}

// Function modules that run code or commands they are handed are refused for
// every class, even with every flag open.
func TestExtensionRFCRefusesGenericExecution(t *testing.T) {
	for _, fm := range []string{"RFC_ABAP_INSTALL_AND_RUN", "rfc_abap_install_and_run_ex", "SXPG_COMMAND_EXECUTE", "SXPG_CALL_SYSTEM"} {
		for _, a := range []struct {
			class mcpext.Class
			op    adt.OperationType
		}{{mcpext.Read, adt.OpRead}, {mcpext.Mutate, adt.OpUpdate}, {mcpext.Execute, adt.OpWorkflow}} {
			e, dials := rfcGate(t, Config{EnableTransports: true, AllowTransportableEdits: true}, a.class, a.op)
			_, err := e.RFC(rfcCtx(t), fm, nil)
			wantRefusal(t, a.class.String()+" "+fm, err, "runs arbitrary code")
			if n := dials(); n != 0 {
				t.Errorf("%s %s dialled %d time(s)", a.class, fm, n)
			}
		}
	}
}

func TestExtensionRFCChecksDeclaredOperationBeforeDial(t *testing.T) {
	e, dials := rfcGate(t, Config{DisallowedOps: "U"}, mcpext.Mutate, adt.OpUpdate)
	_, err := e.RFC(rfcCtx(t), "BAPI_USER_CHANGE", nil)
	wantRefusal(t, "--disallowed-ops U", err, "blocked by safety configuration")
	if n := dials(); n != 0 {
		t.Errorf("refused FM dialled %d time(s)", n)
	}
	// The control: the same call with another op allowed gets to the gateway.
	e, dials = rfcGate(t, Config{DisallowedOps: "U"}, mcpext.Execute, adt.OpWorkflow)
	_, _ = e.RFC(rfcCtx(t), "BAPI_USER_CHANGE", nil)
	if n := dials(); n == 0 {
		t.Error("an allowed op never reached the gateway")
	}
}

// A Mutate or Execute RFC call is a workflow operation too, as rfc op=call
// is: --disallowed-ops W refuses it whatever Op the action declared.
func TestExtensionRFCIsAWorkflowOperation(t *testing.T) {
	e, dials := rfcGate(t, Config{DisallowedOps: "W"}, mcpext.Mutate, adt.OpUpdate)
	_, err := e.RFC(rfcCtx(t), "BAPI_USER_CHANGE", nil)
	wantRefusal(t, "Mutate RFC with W disallowed", err, "blocked by safety configuration")
	if n := dials(); n != 0 {
		t.Errorf("refused FM dialled %d time(s)", n)
	}
	// A Read action's read FMs are not workflow operations.
	r, dials := rfcGate(t, Config{DisallowedOps: "W"}, mcpext.Read, adt.OpRead)
	_, _ = r.RFC(rfcCtx(t), "RFC_PING", nil)
	if n := dials(); n == 0 {
		t.Error("RFC_PING from a Read action never reached the gateway")
	}
}

func TestExtensionRunJob(t *testing.T) {
	t.Run("read-only", func(t *testing.T) {
		e, dials := rfcGate(t, Config{ReadOnly: true}, mcpext.Execute, adt.OpWorkflow)
		_, err := e.RunJob(rfcCtx(t), mcpext.JobRequest{Report: "ZDEMO_REPORT"})
		wantRefusal(t, "RunJob under --read-only", err, "blocked by safety configuration")
		if n := dials(); n != 0 {
			t.Errorf("refused job dialled %d time(s)", n)
		}
	})
	t.Run("disallowed W", func(t *testing.T) {
		e, dials := rfcGate(t, Config{DisallowedOps: "W"}, mcpext.Execute, adt.OpWorkflow)
		_, err := e.RunJob(rfcCtx(t), mcpext.JobRequest{Report: "ZDEMO_REPORT"})
		wantRefusal(t, "RunJob with W disallowed", err, "blocked by safety configuration")
		if n := dials(); n != 0 {
			t.Errorf("refused job dialled %d time(s)", n)
		}
	})
	t.Run("not an Execute action", func(t *testing.T) {
		for _, class := range []mcpext.Class{mcpext.Read, mcpext.Mutate} {
			op := adt.OpRead
			if class == mcpext.Mutate {
				op = adt.OpUpdate
			}
			e, dials := rfcGate(t, Config{}, class, op)
			_, err := e.RunJob(rfcCtx(t), mcpext.JobRequest{Report: "ZDEMO_REPORT"})
			wantRefusal(t, class.String()+" RunJob", err, "needs an Execute action")
			if n := dials(); n != 0 {
				t.Errorf("%s: refused job dialled %d time(s)", class, n)
			}
		}
	})
	t.Run("control", func(t *testing.T) {
		e, dials := rfcGate(t, Config{}, mcpext.Execute, adt.OpWorkflow)
		_, _ = e.RunJob(rfcCtx(t), mcpext.JobRequest{Report: "ZDEMO_REPORT"})
		if n := dials(); n == 0 {
			t.Error("an allowed job never reached the gateway")
		}
	})
}

// The old hole: #340's Env.Safety() returned the live configuration, so a
// handler could switch off --read-only. Nothing an extension is handed can
// reach it now, and a handler run under --read-only leaves it read-only.
func TestExtensionCannotChangeSafety(t *testing.T) {
	envType := reflect.TypeOf(serverEnv{})
	for i := 0; i < envType.NumMethod(); i++ {
		m := envType.Method(i)
		for j := 0; j < m.Type.NumOut(); j++ {
			if out := m.Type.Out(j); out.Kind() == reflect.Pointer && out.Elem().PkgPath() != reflect.TypeOf(mcpext.Response{}).PkgPath() {
				t.Errorf("serverEnv.%s hands out %s", m.Name, out)
			}
		}
	}
	var seen mcpext.Env
	ext := gateExtension{mcpext.Action{Action: "read", Type: "GATEX", Class: mcpext.Read, Op: adt.OpRead,
		Handler: func(_ context.Context, e mcpext.Env, _ string, _ map[string]any) (*mcp.CallToolResult, error) {
			seen = e
			if _, ok := e.(interface{ Safety() *adt.SafetyConfig }); ok {
				t.Error("the Env has a Safety() method")
			}
			return mcp.NewToolResultText("ok"), nil
		}}}
	s := newExtensionServer(t, true, ext)
	if res := callSAP(t, s, "read", "GATEX ZX"); res.IsError {
		t.Fatalf("read action refused: %v", res.Content)
	}
	if seen == nil {
		t.Fatal("handler not called")
	}
	if !s.adtClient.Safety().ReadOnly {
		t.Error("read-only was switched off")
	}
}

func TestExtensionSettingIsNamespacedAndReadOnly(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Chdir(t.TempDir())
	cfg := `{"systems": {"own": {"url": "http://127.0.0.1:1", "client": "001",
	  "extensions": {"gateext": {"depth": 3, "mode": "x"}, "other": {"secret": "s"}}}}}`
	if err := os.WriteFile(".vsp.json", []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	s := NewServer(&Config{BaseURL: "http://127.0.0.1:1", Username: "u", Password: "p", Client: "001"})
	e := serverEnv{s: s, action: gateAction(mcpext.Read, adt.OpRead), ext: "gateext"}
	v, ok := e.Setting("depth")
	var n int
	if !ok || json.Unmarshal(v, &n) != nil || n != 3 {
		t.Errorf("depth: %s %t", v, ok)
	}
	if _, ok := e.Setting("secret"); ok {
		t.Error("another extension's setting is visible")
	}
	if sys := e.System(); sys.Client != "001" || sys.User != "u" {
		t.Errorf("System() = %+v", sys)
	}
}
