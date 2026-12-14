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

// Raw ADT is read-only for every class. These are the critic's exploits
// (writes a Package or ObjectURL could vouch for) and the core's own
// non-read POSTs (test runs, class runs, activation runs).
func TestExtensionRawADTIsReadOnlyForEveryClass(t *testing.T) {
	foreign := "/sap/bc/adt/oo/classes/zcl_foreign"
	for _, req := range []mcpext.Request{
		{Method: "PUT", Path: gateObjectURL + "/source/main"},
		{Method: "POST", Path: gateObjectURL, Query: url.Values{"_action": {"LOCK"}}, Stateful: true},
		{Method: "DELETE", Path: gateObjectURL},
		{Method: "PATCH", Path: gateObjectURL},
		{Method: "POST", Path: "/sap/bc/adt/programs/programs", Body: []byte(`<adtcore:packageRef xmlns:adtcore="http://www.sap.com/adt/core" adtcore:name="ZFOREIGN" name="$TMP"/>`)},
		{Method: "POST", Path: "/sap/bc/adt/activation"},
		{Method: "POST", Path: "/sap/bc/adt/activation/"},
		{Method: "POST", Path: "/sap/bc/adt/activation/runs"},
		{Method: "POST", Path: foreign + "/includes"},
		{Method: "POST", Path: "/sap/bc/adt/oo/classrun/zcl_foreign"},
		{Method: "POST", Path: "/sap/bc/adt/abapunit/testruns"},
		{Method: "POST", Path: "/sap/bc/adt/cts/transportrequests"},
		{Method: "POST", Path: "/sap/bc/adt/CTS/transportrequests"},
	} {
		for _, a := range []struct {
			class mcpext.Class
			op    adt.OperationType
		}{{mcpext.Read, adt.OpRead}, {mcpext.Mutate, adt.OpCreate}, {mcpext.Execute, adt.OpWorkflow}} {
			e, sap := adtGate(t, Config{AllowedPackages: []string{"$TMP"}, EnableTransports: true}, a.class, a.op)
			_, err := e.ADT(context.Background(), req)
			wantRefusal(t, a.class.String()+" "+req.Method+" "+req.Path, err, "refuses")
			if got := sap.take(); len(got) != 0 {
				t.Errorf("%s %s %s: refused write sent %v", a.class, req.Method, req.Path, got)
			}
		}
	}
	// The control: reads go out, the read-POST allowlist matched without case.
	for _, req := range []mcpext.Request{
		{Method: "GET", Path: gateObjectURL},
		{Method: "HEAD", Path: gateObjectURL},
		{Method: "POST", Path: "/sap/bc/adt/checkruns"},
		{Method: "POST", Path: "/sap/bc/adt/repository/informationsystem/usageReferences"},
	} {
		e, sap := adtGate(t, Config{}, mcpext.Mutate, adt.OpUpdate)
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

// /sap/bc/adt/cts/ (any case) is transport management: reading it needs
// --enable-transports, as for the built-in transport tools.
func TestExtensionCTSReadNeedsTransports(t *testing.T) {
	for _, path := range []string{"/sap/bc/adt/cts/transportrequests", "/sap/bc/adt/CTS/transportrequests"} {
		e, sap := adtGate(t, Config{}, mcpext.Read, adt.OpRead)
		_, err := e.ADT(context.Background(), mcpext.Request{Path: path})
		wantRefusal(t, path, err, "transport")
		if got := sap.take(); len(got) != 0 {
			t.Errorf("%s: refused read sent %v", path, got)
		}
	}
	e, sap := adtGate(t, Config{EnableTransports: true}, mcpext.Read, adt.OpRead)
	if _, err := e.ADT(context.Background(), mcpext.Request{Path: "/sap/bc/adt/cts/transportrequests"}); err != nil {
		t.Errorf("with --enable-transports: %v", err)
	}
	if len(sap.take()) == 0 {
		t.Error("the transport read never reached SAP")
	}
}

// typedCalls are the typed writes, each against gateObjectURL (ZDEMO_REPORT,
// which the fake SAP puts in $TMP) or a create in pkg.
func typedCalls(pkg string) map[string]func(context.Context, mcpext.Env) error {
	return map[string]func(context.Context, mcpext.Env) error{
		"CreateObject": func(ctx context.Context, e mcpext.Env) error {
			return e.CreateObject(ctx, mcpext.CreateRequest{Type: "PROG/P", Name: "ZDEMO_NEW", Package: pkg, Description: "demo"})
		},
		"WriteSource": func(ctx context.Context, e mcpext.Env) error {
			_, err := e.WriteSource(ctx, mcpext.WriteRequest{Type: "PROG", Name: "ZDEMO_REPORT", Source: "REPORT zdemo_report.", Mode: "update"})
			return err
		},
		"Activate": func(ctx context.Context, e mcpext.Env) error {
			_, err := e.Activate(ctx, gateObjectURL, "ZDEMO_REPORT")
			return err
		},
		"Delete": func(ctx context.Context, e mcpext.Env) error { return e.Delete(ctx, gateObjectURL, "") },
	}
}

func TestExtensionTypedWritesNeedAMutateOrExecuteAction(t *testing.T) {
	for name, call := range typedCalls("$TMP") {
		e, sap := adtGate(t, Config{}, mcpext.Read, adt.OpRead)
		wantRefusal(t, "Read "+name, call(context.Background(), e), "needs a Mutate or Execute action")
		if got := sap.take(); len(got) != 0 {
			t.Errorf("Read %s sent %v", name, got)
		}
	}
}

func TestExtensionTypedWritesRefusedUnderReadOnlyBeforeTheWire(t *testing.T) {
	for name, call := range typedCalls("$TMP") {
		e, sap := adtGate(t, Config{ReadOnly: true}, mcpext.Mutate, adt.OpUpdate)
		wantRefusal(t, name, call(context.Background(), e), "blocked by safety configuration")
		if got := writes(sap.take()); len(got) != 0 {
			t.Errorf("%s: refused write sent %v", name, got)
		}
	}
}

// The declared Op is checked, and so is the core method's own operation:
// --disallowed-ops A refuses Activate even from an action declaring U.
func TestExtensionTypedWritesCheckBothOperations(t *testing.T) {
	e, sap := adtGate(t, Config{DisallowedOps: "U"}, mcpext.Mutate, adt.OpUpdate)
	wantRefusal(t, "declared U disallowed", typedCalls("$TMP")["Activate"](context.Background(), e), "blocked by safety configuration")
	e2, sap2 := adtGate(t, Config{DisallowedOps: "A"}, mcpext.Mutate, adt.OpUpdate)
	wantRefusal(t, "core A disallowed", typedCalls("$TMP")["Activate"](context.Background(), e2), "blocked by safety configuration")
	e3, sap3 := adtGate(t, Config{DisallowedOps: "D"}, mcpext.Mutate, adt.OpUpdate)
	wantRefusal(t, "core D disallowed", typedCalls("$TMP")["Delete"](context.Background(), e3), "blocked by safety configuration")
	for _, s := range []*fakeSAP{sap, sap2, sap3} {
		if got := writes(s.take()); len(got) != 0 {
			t.Errorf("refused write sent %v", got)
		}
	}
}

// The core methods' package gate: outside --allowed-packages every typed
// write is refused before it writes; inside, it goes out.
func TestExtensionTypedWritesHonourAllowedPackages(t *testing.T) {
	for name, call := range typedCalls("ZFOREIGN") {
		e, sap := adtGate(t, Config{AllowedPackages: []string{"ZIN"}}, mcpext.Mutate, adt.OpUpdate)
		err := call(context.Background(), e)
		if err == nil {
			t.Errorf("%s outside the allowlist accepted", name)
		}
		if got := writes(sap.take()); len(got) != 0 {
			t.Errorf("%s: refused write sent %v", name, got)
		}
	}
	for _, name := range []string{"CreateObject", "Activate", "Delete"} {
		e, sap := adtGate(t, Config{AllowedPackages: []string{"$TMP"}}, mcpext.Mutate, adt.OpUpdate)
		_ = typedCalls("$TMP")[name](context.Background(), e)
		if got := writes(sap.take()); len(got) == 0 {
			t.Errorf("%s inside the allowlist never wrote", name)
		}
	}
}

// A transport named for a write goes through the core's transportable-edit
// check.
func TestExtensionTypedWriteTransportIsChecked(t *testing.T) {
	e, sap := adtGate(t, Config{}, mcpext.Mutate, adt.OpUpdate)
	err := e.Delete(context.Background(), gateObjectURL, "DEVK900123")
	wantRefusal(t, "Delete with a transport", err, "transportable")
	if got := writes(sap.take()); len(got) != 0 {
		t.Errorf("refused write sent %v", got)
	}
}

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

// Function modules that run code, commands, jobs or transactions they are
// handed, or write programs, are refused for every class, even with every
// flag open. Includes the critic's job-step bypass of the import-report
// denylist (BAPI_XBP_JOB_ADD_ABAP_STEP with RDDIMPDP).
func TestExtensionRFCDenylist(t *testing.T) {
	for _, fm := range []string{
		"RFC_ABAP_INSTALL_AND_RUN", "rfc_abap_install_and_run_ex", "SXPG_COMMAND_EXECUTE", "SXPG_CALL_SYSTEM",
		"BAPI_XBP_JOB_ADD_ABAP_STEP", "BAPI_XBP_JOB_ADD_EXT_STEP", "BAPI_XBP_JOB_START_ASAP", "JOB_OPEN", "JOB_SUBMIT", "JOB_CLOSE",
		"SUBST_START_REPORT_IN_BATCH", "ABAP4_CALL_TRANSACTION", "RFC_CALL_TRANSACTION_USING", "RPY_PROGRAM_INSERT", "RPY_PROGRAM_UPDATE", "RPY_DYNPRO_INSERT",
	} {
		for _, a := range []struct {
			class mcpext.Class
			op    adt.OperationType
		}{{mcpext.Read, adt.OpRead}, {mcpext.Mutate, adt.OpUpdate}, {mcpext.Execute, adt.OpWorkflow}} {
			e, dials := rfcGate(t, Config{EnableTransports: true, AllowTransportableEdits: true}, a.class, a.op)
			_, err := e.RFC(rfcCtx(t), fm, map[string]any{"REPORT": "RDDIMPDP"})
			wantRefusal(t, a.class.String()+" "+fm, err, "extension RFC refuses")
			if n := dials(); n != 0 {
				t.Errorf("%s %s dialled %d time(s)", a.class, fm, n)
			}
		}
	}
}

// Function module names are trimmed and upper-cased, and must be made of
// A-Z, 0-9, _ and /.
func TestExtensionRFCNameMustBeWellFormed(t *testing.T) {
	for _, fm := range []string{"RFC_PING\x00", "RFC PING", "RFC_PING;X", "RFC-PING", "", "  ", "TMS_TP_IMPORT\t"} {
		e, dials := rfcGate(t, Config{}, mcpext.Execute, adt.OpWorkflow)
		if _, err := e.RFC(rfcCtx(t), fm, nil); err == nil {
			t.Errorf("%q accepted", fm)
		}
		if n := dials(); n != 0 {
			t.Errorf("%q dialled %d time(s)", fm, n)
		}
	}
	// The control: a lower-case, padded name is normalised and goes out.
	e, dials := rfcGate(t, Config{}, mcpext.Read, adt.OpRead)
	_, _ = e.RFC(rfcCtx(t), "  rfc_ping ", nil)
	if n := dials(); n == 0 {
		t.Error("a normalised RFC_PING never reached the gateway")
	}
}

// RFC cannot be package-gated: under --allowed-packages a Mutate or Execute
// call fails closed; a Read action's read FMs are unaffected.
func TestExtensionRFCFailsClosedUnderAllowedPackages(t *testing.T) {
	for _, a := range []struct {
		class mcpext.Class
		op    adt.OperationType
	}{{mcpext.Mutate, adt.OpUpdate}, {mcpext.Execute, adt.OpWorkflow}} {
		e, dials := rfcGate(t, Config{AllowedPackages: []string{"$TMP"}}, a.class, a.op)
		_, err := e.RFC(rfcCtx(t), "BAPI_USER_CHANGE", nil)
		wantRefusal(t, a.class.String(), err, "--allowed-packages")
		if n := dials(); n != 0 {
			t.Errorf("%s: refused FM dialled %d time(s)", a.class, n)
		}
	}
	r, dials := rfcGate(t, Config{AllowedPackages: []string{"$TMP"}}, mcpext.Read, adt.OpRead)
	_, _ = r.RFC(rfcCtx(t), "RFC_PING", nil)
	if n := dials(); n == 0 {
		t.Error("a read FM under --allowed-packages never reached the gateway")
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

// Activate and Delete name the object in XML or a URL: a dot segment, an
// escape other than %2f, or an XML-special character is refused before the
// wire.
func TestExtensionTypedWritesRefuseUnsafeObjectURLs(t *testing.T) {
	for _, u := range []string{
		gateObjectURL + `"/><adtcore:objectReference adtcore:uri="/sap/bc/adt/programs/programs/zforeign`,
		gateObjectURL + "<x>", gateObjectURL + "&amp;", gateObjectURL + "'",
		"/sap/bc/adt/programs/programs/zdemo_report/../zforeign",
		"/sap/bc/adt/oo/classes/zcl_demo/includes/%2e%2e/%2e%2e/zcl_foreign",
		"/sap/bc/adt/programs/programs/zdemo%5creport",
		"/sap/bc/adt/programs/programs/zdemo\\report",
		"/sap/opu/odata/x",
	} {
		for name, call := range map[string]func(context.Context, mcpext.Env) error{
			"Activate": func(ctx context.Context, e mcpext.Env) error {
				_, err := e.Activate(ctx, u, "ZDEMO_REPORT")
				return err
			},
			"Delete": func(ctx context.Context, e mcpext.Env) error { return e.Delete(ctx, u, "") },
		} {
			e, sap := adtGate(t, Config{}, mcpext.Mutate, adt.OpUpdate)
			if err := call(context.Background(), e); err == nil {
				t.Errorf("%s %q accepted", name, u)
			}
			if got := sap.take(); len(got) != 0 {
				t.Errorf("%s %q sent %v", name, u, got)
			}
		}
	}
	e, sap := adtGate(t, Config{}, mcpext.Mutate, adt.OpUpdate)
	if _, err := e.Activate(context.Background(), gateObjectURL, `ZDEMO"/><x a="`); err == nil {
		t.Error("an XML-special object name was accepted")
	}
	if got := sap.take(); len(got) != 0 {
		t.Errorf("refused activation sent %v", got)
	}
}

// An escaped CTS path cannot slip past the transport read gate.
func TestExtensionEscapedCTSPathRefused(t *testing.T) {
	for _, p := range []string{"/sap/bc/adt/%63ts/transportrequests", "/sap/bc/adt/%43TS/transportrequests", "/sap/bc/adt/c%74s/transportrequests"} {
		e, sap := adtGate(t, Config{}, mcpext.Read, adt.OpRead)
		if _, err := e.ADT(context.Background(), mcpext.Request{Path: p}); err == nil {
			t.Errorf("%s accepted", p)
		}
		if got := sap.take(); len(got) != 0 {
			t.Errorf("%s sent %v", p, got)
		}
	}
}

// RunJob runs whatever its report does, in any package: under
// --allowed-packages it fails closed before dialling.
func TestExtensionRunJobFailsClosedUnderAllowedPackages(t *testing.T) {
	e, dials := rfcGate(t, Config{AllowedPackages: []string{"$TMP"}}, mcpext.Execute, adt.OpWorkflow)
	_, err := e.RunJob(rfcCtx(t), mcpext.JobRequest{Report: "ZDEMO_REPORT"})
	wantRefusal(t, "RunJob under --allowed-packages", err, "--allowed-packages")
	if n := dials(); n != 0 {
		t.Errorf("refused job dialled %d time(s)", n)
	}
}

// %2f decodes to "/" on the server, so the gates match the decoded path: a
// dot segment hidden behind it cannot turn a read POST into an activation, and
// an escaped slash cannot hide /cts/ from the transport check.
func TestExtensionEscapedSlashCannotBendThePath(t *testing.T) {
	for _, req := range []mcpext.Request{
		{Method: "POST", Path: "/sap/bc/adt/abapsource/codecompletion/..%2f../activation/runs"},
		{Method: "POST", Path: "/sap/bc/adt/abapsource/codecompletion/..%2F..%2Factivation%2Fruns"},
		{Method: "POST", Path: "/sap/bc/adt/abapsource/codecompletion/%2e%2e/%2e%2e/activation/runs"},
		{Method: "POST", Path: "/sap/bc/adt/abapsource/codecompletion%2f..%2f..%2factivation/runs"},
		{Method: "POST", Path: "/sap/bc/adt/abapsource%2fcodecompletion/proposal"},
		{Method: "POST", Path: "/sap/bc/adt%2fcheckruns"},
		{Method: "POST", Path: "/sap/bc/adt/datapreview%2ffreestyle"},
		{Method: "GET", Path: "/sap/bc/adt/x/..%2fcts/transportrequests"},
	} {
		for _, class := range []mcpext.Class{mcpext.Read, mcpext.Mutate, mcpext.Execute} {
			e, sap := adtGate(t, Config{ReadOnly: class == mcpext.Read}, class, adt.OpRead)
			if _, err := e.ADT(context.Background(), req); err == nil {
				t.Errorf("%s %s %s accepted", class, req.Method, req.Path)
			}
			if got := sap.take(); len(got) != 0 {
				t.Errorf("%s %s %s sent %v", class, req.Method, req.Path, got)
			}
		}
	}
	for _, p := range []string{"/sap/bc/adt%2fcts/transportrequests", "/sap/bc/adt%2Fcts%2ftransportrequests", "/sap/bc/adt/CTS%2ftransportrequests"} {
		e, sap := adtGate(t, Config{}, mcpext.Read, adt.OpRead)
		_, err := e.ADT(context.Background(), mcpext.Request{Path: p})
		wantRefusal(t, p, err, "transport")
		if got := sap.take(); len(got) != 0 {
			t.Errorf("%s sent %v", p, got)
		}
	}
	// The control: a namespaced object read still goes out.
	e, sap := adtGate(t, Config{ReadOnly: true}, mcpext.Read, adt.OpRead)
	if _, err := e.ADT(context.Background(), mcpext.Request{Path: "/sap/bc/adt/oo/classes/%2fns%2fcl_demo/source/main"}); err != nil {
		t.Errorf("namespaced read: %v", err)
	}
	if len(sap.take()) == 0 {
		t.Error("namespaced read never reached SAP")
	}
}

// A transport-system FM from a Mutate or Execute action is a transport write,
// as for the built-in transport tools: it needs --enable-transports, honours
// --disallowed-ops X and fails closed under --allowed-transports.
func TestExtensionRFCTransportFMsFollowTransportPolicy(t *testing.T) {
	for _, fm := range []string{"TMS_UI_APPEND_TR_REQUEST", "BAPI_CTREQUEST_RELEASE", "TR_RELEASE_REQUEST", "CTS_API_CREATE_CHANGE_REQUEST"} {
		testTransportFMPolicy(t, fm)
	}
}

func testTransportFMPolicy(t *testing.T, fm string) {
	t.Helper()
	for name, cfg := range map[string]struct {
		cfg  Config
		want string
	}{
		"transports off":     {Config{}, "(type X) is blocked"},
		"op X disallowed":    {Config{EnableTransports: true, DisallowedOps: "X"}, "blocked by safety configuration"},
		"allowed transports": {Config{EnableTransports: true, AllowedTransports: []string{"DEVK900001"}}, "--allowed-transports"},
	} {
		e, dials := rfcGate(t, cfg.cfg, mcpext.Mutate, adt.OpUpdate)
		_, err := e.RFC(rfcCtx(t), fm, nil)
		wantRefusal(t, fm+" "+name, err, cfg.want)
		if n := dials(); n != 0 {
			t.Errorf("%s %s: refused FM dialled %d time(s)", fm, name, n)
		}
	}
	e, dials := rfcGate(t, Config{EnableTransports: true}, mcpext.Mutate, adt.OpUpdate)
	_, _ = e.RFC(rfcCtx(t), fm, nil)
	if n := dials(); n == 0 {
		t.Errorf("%s: with --enable-transports the transport FM never reached the gateway", fm)
	}
}

// With --allowed-transports, a raw CTS read must name exactly one listed
// request: a list would show unlisted ones.
func TestExtensionCTSReadHonoursAllowedTransports(t *testing.T) {
	cfg := Config{EnableTransports: true, AllowedTransports: []string{"DEVK900001"}}
	for _, req := range []mcpext.Request{
		{Path: "/sap/bc/adt/cts/transportrequests"},
		{Path: "/sap/bc/adt/cts/transportrequests/DEVK900002"},
		{Path: "/sap/bc/adt/cts/transportrequests/devk900002"},
		{Path: "/sap/bc/adt/cts/transportrequests", Query: map[string][]string{"requestStatus": {"DR"}, "probe": {"DEVK900001"}}},
		{Path: "/sap/bc/adt/cts/transportrequests/searchconfiguration/DEVK900001"},
		{Path: "/sap/bc/adt/cts/transports/DEVK900001"},
	} {
		e, sap := adtGate(t, cfg, mcpext.Read, adt.OpRead)
		_, err := e.ADT(context.Background(), req)
		if err == nil {
			t.Errorf("%s %v: read outside --allowed-transports was not refused", req.Path, req.Query)
		}
		if got := sap.take(); len(got) != 0 {
			t.Errorf("%s: refused read sent %v", req.Path, got)
		}
	}
	e, sap := adtGate(t, cfg, mcpext.Read, adt.OpRead)
	if _, err := e.ADT(context.Background(), mcpext.Request{Path: "/sap/bc/adt/cts/transportrequests/devk900001"}); err != nil {
		t.Errorf("listed request refused: %v", err)
	}
	if len(sap.take()) == 0 {
		t.Error("the listed request never reached SAP")
	}
}
