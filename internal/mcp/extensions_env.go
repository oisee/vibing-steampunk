package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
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
// The checks come in two layers:
//   - the class rules (CheckExtensionADT, CheckExtensionRFC,
//     CheckExtensionJob) depend only on the action and the request, so
//     mcpexttest's fake Env applies the very same functions;
//   - the safety configuration (--read-only, --allowed-ops/--disallowed-ops,
//     --block-free-sql, --allowed-packages) is applied by serverEnv on top.

type serverEnv struct {
	s      *Server
	action mcpext.Action
	ext    string
}

// extensionReadPOSTs are the POSTs a Read action may send: a subset of the
// read-only invariant's readPOSTs, smaller on purpose -- no test runs, debug
// verbs or unlocks until each has a scoped API.
var extensionReadPOSTs = map[string]bool{
	"/sap/bc/adt/datapreview/freestyle":                        true,
	"/sap/bc/adt/datapreview/ddic":                             true,
	"/sap/bc/adt/checkruns":                                    true,
	"/sap/bc/adt/repository/informationsystem/usageReferences": true,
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

// extensionGenericExecFMs run whatever code or command they are handed, so no
// declared class or Op can describe them: refused for every class.
var extensionGenericExecFMs = map[string]bool{
	"RFC_ABAP_INSTALL_AND_RUN":    true, // generates and runs ABAP source passed in
	"RFC_ABAP_INSTALL_AND_RUN_EX": true,
	"SXPG_COMMAND_EXECUTE":        true, // runs an OS command
	"SXPG_COMMAND_EXECUTE_LONG":   true,
	"SXPG_CALL_SYSTEM":            true,
}

// extensionReadFMs are the function modules a Read action may call.
var extensionReadFMs = map[string]bool{
	"RFC_PING":                   true,
	"RFC_SYSTEM_INFO":            true,
	"RFC_GET_FUNCTION_INTERFACE": true,
	"DDIF_FIELDINFO_GET":         true,
	"RFC_READ_TABLE":             true,
}

func extensionMethod(m string) string {
	m = strings.ToUpper(strings.TrimSpace(m))
	if m == "" {
		return http.MethodGet
	}
	return m
}

// CheckExtensionADT applies the class rules to one Env.ADT request of the
// action a: a local ADT path, only Accept and Content-Type headers, no sap-*
// query parameter (the client, user and language are the server's), and for
// a Read action only GET, HEAD and the core's read POSTs. It sends nothing.
func CheckExtensionADT(a mcpext.Action, req mcpext.Request) error {
	method := extensionMethod(req.Method)
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodDelete:
	default:
		return fmt.Errorf("extension ADT method %s is not supported", method)
	}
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
	if a.Class == mcpext.Read {
		if method == http.MethodGet || method == http.MethodHead || (method == http.MethodPost && isExtensionReadPOST(req.Path)) {
			return nil
		}
		return fmt.Errorf("read extension action refuses ADT %s %s", method, req.Path)
	}
	if method == http.MethodGet || method == http.MethodHead {
		return nil
	}
	if a.Class != mcpext.Mutate && a.Class != mcpext.Execute {
		return fmt.Errorf("extension action of unknown class %d refuses ADT %s", int(a.Class), method)
	}
	if req.LockHandle != "" && !req.Stateful {
		return fmt.Errorf("extension ADT: a lock handle needs a stateful request")
	}
	if req.Package != "" {
		return checkCreate(a, method, req)
	}
	if req.ObjectURL == "" && writesAnObject(method, req) {
		return fmt.Errorf("extension ADT %s %s changes an existing object: give its ObjectURL, so the package gate judges it", method, req.Path)
	}
	if req.ObjectURL != "" {
		return checkWriteTarget(req)
	}
	return nil
}

// writesAnObject reports whether a write changes an existing object: PUT,
// DELETE, an _action (LOCK, UNLOCK, ...) or an activation.
func writesAnObject(method string, req mcpext.Request) bool {
	if method == http.MethodPut || method == http.MethodDelete || req.Path == extensionActivationPath {
		return true
	}
	for k := range req.Query {
		if strings.EqualFold(strings.TrimSpace(k), "_action") {
			return true
		}
	}
	return false
}

// checkCreate accepts an explicit Package only for what it can vouch for: a
// create, that is an OpCreate action's POST to a collection, with no
// ObjectURL and no _action, whose body's adtcore:packageRef names that very
// package. Anything else would let the package of a new object vouch for an
// existing one.
func checkCreate(a mcpext.Action, method string, req mcpext.Request) error {
	if a.Op != adt.OpCreate {
		return fmt.Errorf("extension ADT: an explicit Package is only accepted for a create (OpCreate); give ObjectURL for an existing object")
	}
	if method != http.MethodPost || req.ObjectURL != "" || writesAnObject(method, req) || strings.HasPrefix(req.Path, extensionCTSPrefix) {
		return fmt.Errorf("extension ADT: an explicit Package is only accepted for a POST that creates an object, not %s %s", method, req.Path)
	}
	refs, err := packageRefs(req.Body)
	if err != nil {
		return fmt.Errorf("extension ADT create: %w", err)
	}
	for _, r := range refs {
		if !strings.EqualFold(strings.TrimSpace(r), strings.TrimSpace(req.Package)) {
			return fmt.Errorf("extension ADT create: the body puts the object in package %s, not in Package %s", r, req.Package)
		}
	}
	return nil
}

// packageRefs reads the adtcore:packageRef names of a create body. A body
// that does not parse, or names no package, is refused.
func packageRefs(body []byte) ([]string, error) {
	dec := xml.NewDecoder(bytes.NewReader(body))
	var refs []string
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("the body does not parse as XML: %w", err)
		}
		el, ok := tok.(xml.StartElement)
		if !ok || !strings.EqualFold(el.Name.Local, "packageRef") {
			continue
		}
		if el.Name.Space != adtCoreNS {
			return nil, fmt.Errorf("packageRef in namespace %q cannot be checked", el.Name.Space)
		}
		name := ""
		for _, at := range el.Attr {
			if at.Name.Local == "name" && (at.Name.Space == adtCoreNS || at.Name.Space == "") {
				name = at.Value
			}
		}
		if name == "" {
			return nil, fmt.Errorf("a packageRef names no package")
		}
		refs = append(refs, name)
	}
	if len(refs) == 0 {
		return nil, fmt.Errorf("the body names no adtcore:packageRef to check against Package")
	}
	return refs, nil
}

const extensionCTSPrefix = "/sap/bc/adt/cts/"

// extensionCorrNr lifts the transport request a write names (corrNr, in any
// case) out of the query, so the core's transport checks see it. Two
// different requests in one call are refused.
func extensionCorrNr(req mcpext.Request) (string, error) {
	tr := ""
	for k, vs := range req.Query {
		if !strings.EqualFold(strings.TrimSpace(k), "corrNr") {
			continue
		}
		for _, v := range vs {
			v = strings.ToUpper(strings.TrimSpace(v))
			if v == "" {
				continue
			}
			if tr != "" && tr != v {
				return "", fmt.Errorf("extension ADT names two transport requests, %s and %s", tr, v)
			}
			tr = v
		}
	}
	return tr, nil
}

// checkWriteTarget ties a write to the object the package gate judges: the
// Path must be ObjectURL or sit below it, so the package checked is the
// package of what is written. An activation names its objects in the body;
// each of them must sit under ObjectURL.
func checkWriteTarget(req mcpext.Request) error {
	obj := strings.TrimRight(req.ObjectURL, "/")
	if err := adt.CheckExtensionPath(obj); err != nil {
		return fmt.Errorf("extension ADT ObjectURL: %w", err)
	}
	if req.Path == extensionActivationPath {
		uris, err := activationURIs(req.Body)
		if err != nil {
			return fmt.Errorf("extension ADT activation: %w", err)
		}
		for _, u := range uris {
			if !underObject(u, obj) {
				return fmt.Errorf("extension ADT activation of %s is not under ObjectURL %s", u, obj)
			}
		}
		return nil
	}
	if !underObject(req.Path, obj) {
		return fmt.Errorf("extension ADT %s %s does not write ObjectURL %s: the package gate must judge the object written", extensionMethod(req.Method), req.Path, obj)
	}
	return nil
}

const extensionActivationPath = "/sap/bc/adt/activation"

const adtCoreNS = "http://www.sap.com/adt/core"

// activationURIs reads the objects an activation body names: every uri
// attribute in the ADT core namespace, whatever its prefix or quoting. A body
// that does not parse, a uri attribute outside that namespace, an object
// reference without one, or a body naming nothing is refused: what cannot be
// checked is not sent.
func activationURIs(body []byte) ([]string, error) {
	dec := xml.NewDecoder(bytes.NewReader(body))
	var uris []string
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("the body does not parse as XML: %w", err)
		}
		el, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		found := false
		for _, at := range el.Attr {
			if !strings.EqualFold(at.Name.Local, "uri") {
				continue
			}
			if at.Name.Space != adtCoreNS {
				return nil, fmt.Errorf("uri attribute %q of <%s> is not in the ADT core namespace, so it cannot be checked", at.Name.Space+":"+at.Name.Local, el.Name.Local)
			}
			uris = append(uris, at.Value)
			found = true
		}
		if strings.EqualFold(el.Name.Local, "objectReference") && !found {
			return nil, fmt.Errorf("an objectReference names no adtcore:uri, so it cannot be checked")
		}
	}
	if len(uris) == 0 {
		return nil, fmt.Errorf("the body names no object (adtcore:uri) to check against ObjectURL")
	}
	return uris, nil
}

// underObject reports whether path is obj or below it. ADT object URLs are
// compared without case: SAP lower-cases names in them, callers do not
// always.
func underObject(path, obj string) bool {
	if i := strings.IndexAny(path, "?#"); i >= 0 {
		path = path[:i]
	}
	p, o := strings.ToLower(path), strings.ToLower(obj)
	return p == o || strings.HasPrefix(p, o+"/")
}

func isExtensionReadPOST(path string) bool {
	if extensionReadPOSTs[path] {
		return true
	}
	for _, p := range extensionReadPOSTPrefixes {
		if strings.HasPrefix(path, p) {
			return true
		}
	}
	return false
}

// CheckExtensionRFC applies the class rules to one Env.RFC call of the action
// a. The transport-import denylist comes first, for every class; a Read
// action may then call only the core's read function modules.
func CheckExtensionRFC(a mcpext.Action, fm string) error {
	fm = strings.ToUpper(strings.TrimSpace(fm))
	if err := adt.RefuseTransportImport(fm); err != nil {
		return err
	}
	if fm == "" {
		return fmt.Errorf("extension RFC: a function module name is required")
	}
	if extensionGenericExecFMs[fm] {
		return fmt.Errorf("extension RFC refuses %s: it runs arbitrary code, which no declared class or operation describes", fm)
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
	transport, err := extensionCorrNr(req)
	if err != nil {
		return nil, err
	}
	write := e.action.Class != mcpext.Read && method != http.MethodGet && method != http.MethodHead
	op := e.action.Op
	// Transport management is OpTransport whatever the action declared, so
	// --enable-transports, --transport-read-only and --allowed-transports hold
	// for it, as for the built-in transport tools.
	if strings.HasPrefix(req.Path, extensionCTSPrefix) {
		op = adt.OpTransport
		if err := e.safety().CheckOperation(adt.OpTransport, e.opName("ADT "+req.Path)); err != nil {
			return nil, err
		}
		if err := e.safety().CheckTransport(transport, e.opName("ADT "+req.Path), write); err != nil {
			return nil, err
		}
	}
	if method == http.MethodPost && extensionFreeSQLPOSTs[req.Path] {
		if err := e.safety().CheckOperation(adt.OpFreeSQL, e.opName("data preview")); err != nil {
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
	var mutation *adt.MutationContext
	if write {
		// The core mutation gate: the operation again, then the package
		// allowlist, which resolves ObjectURL (or checks Package on a create)
		// and refuses what it cannot verify, then the transport: a corrNr
		// needs --allow-transportable-edits and must pass --allowed-transports.
		mutation = &adt.MutationContext{Op: op, OpName: e.opName("ADT " + method),
			ObjectURL: req.ObjectURL, Package: req.Package, LockHandle: req.LockHandle, Transport: transport}
	}
	r, err := e.s.adtClient.ExtensionRequest(ctx, method, req.Path, req.Query, accept, contentType, req.Body, req.Stateful, mutation)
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

func (e serverEnv) RFC(ctx context.Context, fm string, params map[string]any) (_ map[string]any, rfcErr error) {
	if err := CheckExtensionRFC(e.action, fm); err != nil {
		return nil, err
	}
	fm = strings.ToUpper(strings.TrimSpace(fm))
	if err := e.safety().CheckOperation(e.action.Op, e.opName("RFC "+fm)); err != nil {
		return nil, err
	}
	// A function module does whatever it is written to do, so a call outside
	// the read allowlist is also a workflow operation, as
	// SAP(action="rfc", op=call) is: --disallowed-ops W refuses it.
	if e.action.Class != mcpext.Read {
		if err := e.safety().CheckOperation(adt.OpWorkflow, e.opName("RFC "+fm)); err != nil {
			return nil, err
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
