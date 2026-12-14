package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strings"

	openrfc "github.com/oisee/open-rfc-go/rfc"

	"github.com/oisee/vibing-steampunk/pkg/adt"
	"github.com/oisee/vibing-steampunk/pkg/config"
	"github.com/oisee/vibing-steampunk/pkg/mcpext"
	"github.com/oisee/vibing-steampunk/pkg/saprfc"
)

// An extension handler gets a serverEnv bound to the action being run: the
// gates below read that action's declared Class and Op on every call, so a
// handler cannot borrow another action's rights or skip a check. Nothing here
// hands out the ADT client, the RFC client, cookies, credentials or the
// safety configuration.
//
// v0 keeps raw ADT read-only for every class. Repository writes go through
// typed methods that call the core's own gated client methods (CreateObject,
// WriteSource, ActivateGated, DeleteObjectGated), so checkMutation, the
// package allowlist, the transport checks, the lock session (#91) and the
// operation filters apply exactly as they do for the built-in tools.
//
// The checks come in two layers:
//   - the class rules (CheckExtensionADT, CheckExtensionRFC,
//     CheckExtensionJob, CheckExtensionMutation) depend only on the action
//     and the request, so mcpexttest's fake Env applies the very same
//     functions;
//   - the safety configuration (--read-only, --allowed-ops/--disallowed-ops,
//     --block-free-sql, --allowed-packages, transports) is applied by
//     serverEnv and by the core client methods on top.

type serverEnv struct {
	s      *Server
	action mcpext.Action
	ext    string
}

// extensionReadPOSTs are the POSTs any action may send through raw ADT: a
// subset of the read-only invariant's readPOSTs, smaller on purpose -- no
// test runs, debug verbs, class runs or unlocks. Matched without case.
var extensionReadPOSTs = map[string]bool{
	"/sap/bc/adt/datapreview/freestyle":                        true,
	"/sap/bc/adt/datapreview/ddic":                             true,
	"/sap/bc/adt/checkruns":                                    true,
	"/sap/bc/adt/repository/informationsystem/usagereferences": true,
	"/sap/bc/adt/repository/nodestructure":                     true,
	"/sap/bc/adt/navigation/target":                            true,
	"/sap/bc/adt/abapsource/prettyprinter":                     true,
	"/sap/bc/adt/abapsource/typehierarchy":                     true,
}

// extensionReadPOSTPrefixes are read POSTs addressed below a path.
var extensionReadPOSTPrefixes = []string{"/sap/bc/adt/abapsource/codecompletion/"}

// extensionFreeSQLPOSTs take a caller's SQL statement: OpFreeSQL as well.
var extensionFreeSQLPOSTs = map[string]bool{
	"/sap/bc/adt/datapreview/freestyle": true,
	"/sap/bc/adt/datapreview/ddic":      true,
}

const extensionCTSPrefix = "/sap/bc/adt/cts/"

// extensionReadFMs are the function modules a Read action may call.
var extensionReadFMs = map[string]bool{
	"RFC_PING":                   true,
	"RFC_SYSTEM_INFO":            true,
	"RFC_GET_FUNCTION_INTERFACE": true,
	"DDIF_FIELDINFO_GET":         true,
	"RFC_READ_TABLE":             true,
}

// extensionDeniedFMs are refused for every class: they run code, commands,
// jobs or transactions they are handed, or write programs, so no declared
// class or operation describes them. Jobs go through RunJob, programs
// through WriteSource.
var extensionDeniedFMs = map[string]bool{
	"RFC_ABAP_INSTALL_AND_RUN":    true, // generates and runs ABAP source passed in
	"RFC_ABAP_INSTALL_AND_RUN_EX": true,
	"SXPG_COMMAND_EXECUTE":        true, // OS commands
	"SXPG_COMMAND_EXECUTE_LONG":   true,
	"SXPG_CALL_SYSTEM":            true,
	"JOB_OPEN":                    true, // background jobs outside RunJob
	"JOB_SUBMIT":                  true,
	"JOB_CLOSE":                   true,
	"SUBST_START_REPORT_IN_BATCH": true,
	"RPY_PROGRAM_INSERT":          true, // program writers outside WriteSource
	"RPY_PROGRAM_UPDATE":          true,
	"RPY_INCLUDE_INSERT":          true,
	"RPY_INCLUDE_UPDATE":          true,
	"RPY_FUNCTIONMODULE_INSERT":   true,
	"RPY_FUNCTIONMODULE_UPDATE":   true,
	"RS_FUNCTIONMODULE_INSERT":    true,
	"RS_FUNCTION_POOL_INSERT":     true,
	"INSERT_REPORT":               true,
}

// extensionFMName is the shape a function module name must have.
var extensionFMName = regexp.MustCompile(`^[A-Z0-9_/]+$`)

// extensionDeniedFM reports why a function module is refused to every
// extension, or "" when it is not.
func extensionDeniedFM(fm string) string {
	switch {
	case extensionDeniedFMs[fm]:
		return "it runs code, jobs or commands, or writes programs, outside the gated Env methods"
	case strings.HasPrefix(fm, "BAPI_XBP_"):
		return "background jobs go through RunJob"
	case strings.Contains(fm, "CALL_TRANSACTION"):
		return "it runs a transaction"
	case strings.HasPrefix(fm, "RPY_") && (strings.HasSuffix(fm, "_INSERT") || strings.HasSuffix(fm, "_UPDATE")):
		return "it writes repository objects outside the gated Env methods"
	}
	return ""
}

func extensionMethod(m string) string {
	m = strings.ToUpper(strings.TrimSpace(m))
	if m == "" {
		return http.MethodGet
	}
	return m
}

// CheckExtensionADT applies the class rules to one Env.ADT request. Raw ADT
// is read-only for every class: GET, HEAD and the core's read POSTs, on a
// local ADT path, with only Accept and Content-Type headers and no sap-*
// query parameter (the client, user and language are the server's). It sends
// nothing.
func CheckExtensionADT(a mcpext.Action, req mcpext.Request) error {
	if a.Class != mcpext.Read && a.Class != mcpext.Mutate && a.Class != mcpext.Execute {
		return fmt.Errorf("extension action of unknown class %d refuses ADT", int(a.Class))
	}
	method := extensionMethod(req.Method)
	if err := adt.CheckExtensionPath(req.Path); err != nil {
		return err
	}
	for k := range req.Headers {
		if !strings.EqualFold(k, "Accept") && !strings.EqualFold(k, "Content-Type") {
			return fmt.Errorf("extension ADT header %q is not allowed", k)
		}
	}
	for k := range req.Query {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(k)), "sap-") {
			return fmt.Errorf("extension ADT query parameter %q is not allowed: the client, user and language are the server's", k)
		}
	}
	if method == http.MethodGet || method == http.MethodHead || (method == http.MethodPost && isExtensionReadPOST(req.Path)) {
		return nil
	}
	return fmt.Errorf("extension ADT refuses %s %s: raw ADT is read-only; write with CreateObject, WriteSource, Activate or Delete", method, req.Path)
}

// isExtensionReadPOST reports whether path is a read POST both as written
// and as the server routes it (%2f decoded to "/"), so an escaped slash can
// neither reach a read POST from elsewhere nor leave one.
func isExtensionReadPOST(path string) bool {
	return matchesExtensionReadPOST(strings.ToLower(path)) && matchesExtensionReadPOST(adt.DecodedExtensionPath(path))
}

func matchesExtensionReadPOST(p string) bool {
	if extensionReadPOSTs[p] {
		return true
	}
	for _, pre := range extensionReadPOSTPrefixes {
		if strings.HasPrefix(p, pre) {
			return true
		}
	}
	return false
}

// extensionPathIs reports whether path, as written or as the server routes
// it, satisfies match: the deny-side checks (free SQL, transports) take
// either form.
func extensionPathIs(path string, match func(string) bool) bool {
	return match(strings.ToLower(path)) || match(adt.DecodedExtensionPath(path))
}

// CheckExtensionMutation applies the class rules to a typed write: Mutate
// and Execute actions only. The operation, package and transport checks are
// the core client method's own.
func CheckExtensionMutation(a mcpext.Action, what string) error {
	if a.Class != mcpext.Mutate && a.Class != mcpext.Execute {
		return fmt.Errorf("%s needs a Mutate or Execute action, not %s", what, a.Class)
	}
	return nil
}

// normalizeFM trims and upper-cases a function module name and refuses one
// that is not made of A-Z, 0-9, _ and /.
func normalizeFM(fm string) (string, error) {
	fm = strings.ToUpper(strings.TrimSpace(fm))
	if fm == "" {
		return "", fmt.Errorf("extension RFC: a function module name is required")
	}
	if !extensionFMName.MatchString(fm) {
		return "", fmt.Errorf("extension RFC: %q is not a function module name (A-Z, 0-9, _ and / only)", fm)
	}
	return fm, nil
}

// CheckExtensionRFC applies the class rules to one Env.RFC call of the action
// a. The name must be well formed; the transport-import denylist and the
// extension denylist come first, for every class; a Read action may then call
// only the core's read function modules.
func CheckExtensionRFC(a mcpext.Action, fm string) error {
	fm, err := normalizeFM(fm)
	if err != nil {
		return err
	}
	if err := adt.RefuseTransportImport(fm); err != nil {
		return err
	}
	if why := extensionDeniedFM(fm); why != "" {
		return fmt.Errorf("extension RFC refuses %s: %s", fm, why)
	}
	switch a.Class {
	case mcpext.Read:
		if !extensionReadFMs[fm] {
			return fmt.Errorf("read extension action refuses RFC %s: not a core read function module", fm)
		}
	case mcpext.Mutate, mcpext.Execute:
	default:
		return fmt.Errorf("extension action of unknown class %d refuses RFC %s", int(a.Class), fm)
	}
	return nil
}

// CheckExtensionJob applies the class rules to Env.RunJob: never a report
// that drives a transport import, and Execute actions only.
func CheckExtensionJob(a mcpext.Action, job mcpext.JobRequest) error {
	if err := adt.RefuseTransportImportReport(job.Report); err != nil {
		return err
	}
	if a.Class != mcpext.Execute {
		return fmt.Errorf("RunJob needs an Execute action, not %s", a.Class)
	}
	return nil
}

func (e serverEnv) safety() *adt.SafetyConfig { return e.s.adtClient.Safety() }

func (e serverEnv) opName(what string) string {
	return "extension " + e.ext + " " + e.action.Key() + " " + what
}

func (e serverEnv) ADT(ctx context.Context, req mcpext.Request) (*mcpext.Response, error) {
	if err := CheckExtensionADT(e.action, req); err != nil {
		return nil, err
	}
	method := extensionMethod(req.Method)
	if err := e.safety().CheckOperation(e.action.Op, e.opName("ADT")); err != nil {
		return nil, err
	}
	if method == http.MethodPost && extensionPathIs(req.Path, func(p string) bool { return extensionFreeSQLPOSTs[p] }) {
		if err := e.safety().CheckOperation(adt.OpFreeSQL, e.opName("data preview")); err != nil {
			return nil, err
		}
	}
	// Reading transport requests is a transport operation, as for the
	// built-in transport tools: it needs --enable-transports (or
	// --allow-transportable-edits for reads).
	if extensionPathIs(req.Path, func(p string) bool { return strings.HasPrefix(p, extensionCTSPrefix) }) {
		if err := e.safety().CheckTransport("", e.opName("ADT "+req.Path), false); err != nil {
			return nil, err
		}
		if err := e.checkCTSWhitelist(req); err != nil {
			return nil, err
		}
	}
	var accept, contentType string
	for k, v := range req.Headers {
		if strings.EqualFold(k, "Accept") {
			accept = v
		} else {
			contentType = v
		}
	}
	r, err := e.s.adtClient.ExtensionRequest(ctx, method, req.Path, req.Query, accept, contentType, req.Body, req.Stateful)
	if err != nil {
		return nil, err
	}
	return &mcpext.Response{StatusCode: r.StatusCode, Headers: extensionResponseHeaders(r.Headers), Body: r.Body}, nil
}

// extensionResponseHeaders is what an extension sees of SAP's answer headers:
// the content and caching ones, and sap-adt-* ones that are not cookie,
// token, session or auth material. Set-Cookie, x-csrf-token and the rest of
// the session stay with the core.
func extensionResponseHeaders(h http.Header) map[string][]string {
	out := map[string][]string{}
	for k, vs := range h {
		ck := http.CanonicalHeaderKey(k)
		lk := strings.ToLower(ck)
		ok := extensionResponseHeaderAllow[ck]
		if !ok && strings.HasPrefix(lk, "sap-adt-") {
			ok = true
			for _, bad := range []string{"cookie", "token", "csrf", "session", "auth", "secret", "password"} {
				if strings.Contains(lk, bad) {
					ok = false
				}
			}
		}
		if ok {
			out[ck] = append([]string(nil), vs...)
		}
	}
	return out
}

var extensionResponseHeaderAllow = map[string]bool{
	"Content-Type": true, "Content-Length": true, "Location": true, "Etag": true, "Last-Modified": true,
}

// The typed writes. Each checks the class, then the declared Op, then calls
// the core client method, whose own gate checks its operation, the package
// allowlist and the transport. The context drops any "package already
// checked" mark first.

func (e serverEnv) mutationGate(ctx context.Context, what string) (context.Context, error) {
	if err := CheckExtensionMutation(e.action, what); err != nil {
		return nil, err
	}
	if err := e.safety().CheckOperation(e.action.Op, e.opName(what)); err != nil {
		return nil, err
	}
	return adt.WithoutMutationMarks(ctx), nil
}

func (e serverEnv) CreateObject(ctx context.Context, req mcpext.CreateRequest) error {
	ctx, err := e.mutationGate(ctx, "CreateObject")
	if err != nil {
		return err
	}
	return e.s.adtClient.CreateObject(ctx, adt.CreateObjectOptions{
		ObjectType: adt.CreatableObjectType(strings.ToUpper(strings.TrimSpace(req.Type))), Name: req.Name,
		Description: req.Description, PackageName: req.Package, Transport: req.Transport, ParentName: req.Parent,
	})
}

func (e serverEnv) WriteSource(ctx context.Context, req mcpext.WriteRequest) (*mcpext.WriteResult, error) {
	ctx, err := e.mutationGate(ctx, "WriteSource")
	if err != nil {
		return nil, err
	}
	mode := adt.WriteSourceMode(strings.ToLower(strings.TrimSpace(req.Mode)))
	switch mode {
	case "", adt.WriteModeUpsert, adt.WriteModeCreate, adt.WriteModeUpdate:
	default:
		return nil, fmt.Errorf("WriteSource: mode %q is not upsert, create or update", req.Mode)
	}
	r, err := e.s.adtClient.WriteSource(ctx, strings.ToUpper(strings.TrimSpace(req.Type)), req.Name, req.Source, &adt.WriteSourceOptions{
		Mode: mode, Package: req.Package, Description: req.Description, Transport: req.Transport,
	})
	if r == nil {
		return nil, err
	}
	out := &mcpext.WriteResult{ObjectURL: r.ObjectURL, Mode: r.Mode, Transport: r.Transport, Success: r.Success}
	if r.Activation != nil {
		out.Messages = r.Activation.MessageLines(adt.ActivationMessageLimit)
	}
	if err == nil {
		err = adt.WriteSourceResultError(r)
	}
	return out, err
}

// checkExtensionObjectURL refuses an object URL a typed write could not
// name safely: it must be a plain local ADT path (CheckExtensionPath: no dot
// segments, no escape but %2f) with no XML-special character in it.
func checkExtensionObjectURL(objectURL string) error {
	if err := adt.CheckExtensionPath(objectURL); err != nil {
		return err
	}
	if strings.ContainsAny(objectURL, "\"<>&'\\") {
		return fmt.Errorf("extension object URL %q holds a character an object URL cannot have", objectURL)
	}
	return nil
}

func (e serverEnv) Activate(ctx context.Context, objectURL, name string) (*mcpext.ActivateResult, error) {
	ctx, err := e.mutationGate(ctx, "Activate")
	if err != nil {
		return nil, err
	}
	if err := checkExtensionObjectURL(objectURL); err != nil {
		return nil, err
	}
	if strings.ContainsAny(name, "\"<>&'") {
		return nil, fmt.Errorf("extension Activate: object name %q holds an XML-special character", name)
	}
	r, err := e.s.adtClient.ActivateGated(ctx, objectURL, name)
	if r == nil {
		return nil, err
	}
	out := &mcpext.ActivateResult{Success: r.Success, Messages: r.MessageLines(adt.ActivationMessageLimit)}
	if err == nil {
		err = adt.ActivationResultError(r)
	}
	return out, err
}

func (e serverEnv) Delete(ctx context.Context, objectURL, transport string) error {
	ctx, err := e.mutationGate(ctx, "Delete")
	if err != nil {
		return err
	}
	if err := checkExtensionObjectURL(objectURL); err != nil {
		return err
	}
	note, err := e.s.adtClient.DeleteObjectGated(ctx, objectURL, transport)
	if err == nil && note != "" {
		e.Logf("%s", note)
	}
	return err
}

func (e serverEnv) RFC(ctx context.Context, fm string, params map[string]any) (_ map[string]any, rfcErr error) {
	if err := CheckExtensionRFC(e.action, fm); err != nil {
		return nil, err
	}
	fm, _ = normalizeFM(fm)
	if err := e.safety().CheckOperation(e.action.Op, e.opName("RFC "+fm)); err != nil {
		return nil, err
	}
	if e.action.Class != mcpext.Read {
		// A function module does whatever it is written to do, so a call
		// outside the read allowlist is also a workflow operation, as
		// SAP(action="rfc", op=call) is: --disallowed-ops W refuses it.
		if err := e.safety().CheckOperation(adt.OpWorkflow, e.opName("RFC "+fm)); err != nil {
			return nil, err
		}
		// A transport-system function module changes requests or the import
		// queue: it is a transport write, as for the built-in transport tools.
		if extensionTransportFM(fm) {
			if err := e.safety().CheckOperation(adt.OpTransport, e.opName("RFC "+fm)); err != nil {
				return nil, err
			}
			if err := e.safety().CheckTransport("", e.opName("RFC "+fm), true); err != nil {
				return nil, err
			}
			if len(e.safety().AllowedTransports) > 0 {
				return nil, fmt.Errorf("extension RFC %s is refused under --allowed-transports: a function module call cannot be checked against a request", fm)
			}
		}
		// RFC cannot be package-gated: with --allowed-packages set, a
		// non-read call fails closed.
		if len(e.safety().AllowedPackages) > 0 {
			return nil, fmt.Errorf("extension RFC %s is refused under --allowed-packages: a function module call cannot be checked against a package", fm)
		}
	}
	// A WHERE clause is a free query on any table, whatever the class, as in
	// SAP(action="rfc", op=read_table).
	if fm == "RFC_READ_TABLE" && hasRFCOptions(params) {
		if err := e.safety().CheckOperation(adt.OpFreeSQL, e.opName("RFC_READ_TABLE OPTIONS")); err != nil {
			return nil, err
		}
	}
	// No params: the server's own gateway and logon, never a per-call host,
	// system number or destination.
	c, release, err := e.s.rfcClientFor(ctx, map[string]any{})
	if err != nil {
		return nil, err
	}
	defer release()
	defer e.dropDeadRFC(ctx, &rfcErr)
	r, err := c.Call(ctx, fm, openrfc.Params(params))
	if err != nil {
		return nil, err
	}
	b, err := json.Marshal(r)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.UseNumber()
	if err := dec.Decode(&out); err != nil {
		return nil, err
	}
	return out, nil
}

// dropDeadRFC forgets the shared RFC client after its connection died, as
// SAP(action="rfc") does, so one dead connection does not poison later calls.
func (e serverEnv) dropDeadRFC(ctx context.Context, err *error) {
	if *err != nil && (errors.Is(*err, openrfc.ErrTransport) || errors.Is(*err, openrfc.ErrClosed)) {
		e.s.dropSharedRFC(ctx)
	}
}

func hasRFCOptions(params map[string]any) bool {
	for k, v := range params {
		if !strings.EqualFold(k, "OPTIONS") {
			continue
		}
		switch x := v.(type) {
		case nil:
			return false
		case string:
			return strings.TrimSpace(x) != ""
		case []any:
			return len(x) > 0
		case []map[string]any:
			return len(x) > 0
		default:
			return true
		}
	}
	return false
}

func (e serverEnv) RunJob(ctx context.Context, job mcpext.JobRequest) (_ *mcpext.JobResult, rfcErr error) {
	if err := CheckExtensionJob(e.action, job); err != nil {
		return nil, err
	}
	// The core's own job runner, gated as SAP(action="rfc", op=run).
	if err := e.safety().CheckOperation(adt.OpWorkflow, e.opName("RunJob")); err != nil {
		return nil, err
	}
	// A job runs whatever its report does, in any package: with
	// --allowed-packages set it fails closed, as a non-read RFC call does.
	// (A scratch report written to $TMP and then run could do anything.)
	if len(e.safety().AllowedPackages) > 0 {
		return nil, fmt.Errorf("extension RunJob is refused under --allowed-packages: a job cannot be checked against a package")
	}
	params := make([]saprfc.ReportParam, len(job.Params))
	for i, p := range job.Params {
		params[i] = saprfc.ReportParam{Name: p.Name, Kind: p.Kind, Sign: p.Sign, Option: p.Option, Low: p.Low, High: p.High}
	}
	c, release, err := e.s.rfcClientFor(ctx, map[string]any{})
	if err != nil {
		return nil, err
	}
	defer release()
	defer e.dropDeadRFC(ctx, &rfcErr)
	r, err := saprfc.RunReportWith(ctx, c, saprfc.ReportRequest{Report: job.Report, JobName: job.JobName, Variant: job.Variant, Params: params, Wait: job.Wait})
	if r == nil {
		return nil, err
	}
	out := &mcpext.JobResult{Report: r.Report, JobName: r.JobName, JobCount: r.JobCount, Status: r.Status, StatusFor: r.StatusFor,
		Spool: r.Spool, Started: r.Started, SpoolTruncated: r.SpoolTruncated}
	for _, line := range r.JobLog {
		out.JobLog = append(out.JobLog, mcpext.JobLogEntry{Date: line.Date, Time: line.Time, Type: line.Type, ID: line.ID, No: line.No, Text: line.Text, Program: line.Program})
	}
	return out, err
}

// System reports what the server knows without asking SAP: the pinned or
// verified SID, the client and the logon user. No URL, password or cookie.
func (e serverEnv) System() mcpext.SystemInfo {
	out := mcpext.SystemInfo{Client: e.s.config.Client, User: e.s.config.Username}
	if e.s.config.Expect != nil {
		out.SID = e.s.config.Expect.SID
	}
	if _, verified, _ := e.s.adtClient.IdentityStatus(); verified != nil {
		out.SID, out.Client, out.User = verified.SID, verified.Client, verified.User
	}
	return out
}

// Setting reads systems.<system>.extensions.<this extension>.<key> from
// .vsp.json for the server's own system; another extension's block is not
// reachable.
func (e serverEnv) Setting(key string) (json.RawMessage, bool) {
	cfg, _, err := config.LoadSystems()
	if err != nil || cfg == nil {
		return nil, false
	}
	_, sys, ok, err := e.s.ownSystem(cfg)
	if err != nil || !ok {
		return nil, false
	}
	for name, settings := range sys.Extensions {
		if strings.EqualFold(name, e.ext) {
			v, ok := settings[key]
			if !ok {
				return nil, false
			}
			b, err := json.Marshal(v)
			return json.RawMessage(b), err == nil
		}
	}
	return nil, false
}

func (e serverEnv) Logf(format string, args ...any) {
	if e.s.config.Verbose {
		fmt.Fprintf(os.Stderr, "[%s] %s\n", e.ext, fmt.Sprintf(format, args...))
	}
}

// extensionTransportFM reports whether fm belongs to the transport system
// (CTS, TMS, the TR_ and TRINT_ request API, the BAPI_CTREQUEST_ BAPIs).
func extensionTransportFM(fm string) bool {
	for _, p := range []string{"TMS_", "CTS_", "TR_", "TRINT_", "SCTS_", "STMS_", "BAPI_CTREQUEST_"} {
		if strings.HasPrefix(fm, p) {
			return true
		}
	}
	return false
}

// extensionRequestNumber matches a transport request number (alphanumeric
// since S/4 Cloud: <SID>K<6>).
var extensionRequestNumber = regexp.MustCompile(`^[A-Z0-9]{3}K[A-Z0-9]{6}$`)

// checkCTSWhitelist applies --allowed-transports to a raw CTS read: with a
// whitelist set, the path must be one request's resource,
// /sap/bc/adt/cts/transportrequests/<request>[/...], and that request must be
// listed. A collection read or search would show unlisted requests whatever
// its query says, so anything else is refused.
func (e serverEnv) checkCTSWhitelist(req mcpext.Request) error {
	if len(e.safety().AllowedTransports) == 0 {
		return nil
	}
	refuse := fmt.Errorf("extension ADT %s is refused under --allowed-transports: a CTS read must be one listed request's /sap/bc/adt/cts/transportrequests/<request>", req.Path)
	rest, ok := strings.CutPrefix(strings.ToLower(req.Path), "/sap/bc/adt/cts/transportrequests/")
	if !ok {
		return refuse
	}
	number, _, _ := strings.Cut(rest, "/")
	number = strings.ToUpper(number)
	if !extensionRequestNumber.MatchString(number) {
		return refuse
	}
	return e.safety().CheckTransport(number, e.opName("ADT "+req.Path), false)
}
