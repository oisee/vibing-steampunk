package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"sort"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"

	"github.com/oisee/vibing-steampunk/pkg/adt"
	"github.com/oisee/vibing-steampunk/pkg/config"
	"github.com/oisee/vibing-steampunk/pkg/mcpext"
	"github.com/oisee/vibing-steampunk/pkg/saprfc"
)

// Extensions (pkg/mcpext) add SAP() actions from outside this module. They
// are tried after every built-in router. The action is checked before its
// handler, and its bound Env checks each transport call again.

// ValidateExtensions refuses a set of extensions that conflict with each
// other or with a built-in action or type. vsp.Run calls it before anything
// starts; there is no "first one wins".
func ValidateExtensions(exts []mcpext.Extension) error {
	return mcpext.Validate(exts, isBuiltinRouteLiteral)
}

// isBuiltinRouteLiteral reports whether a built-in router matches the literal
// as an action, target type, type or op. builtinRouteLiterals is checked
// against the routers' source by TestBuiltinRouteLiteralsAreCurrent.
func isBuiltinRouteLiteral(lit string) bool {
	return builtinRouteLiterals[lit] || builtinRouteLiterals[strings.ToUpper(lit)] || builtinRouteLiterals[strings.ToLower(lit)]
}

type extAction struct {
	ext    mcpext.Extension
	action mcpext.Action
}

// indexExtensions maps "action TYPE" (or "action" for an action without a
// target) to the extension action serving it.
func indexExtensions(exts []mcpext.Extension) map[string]extAction {
	if len(exts) == 0 {
		return nil
	}
	if err := ValidateExtensions(exts); err != nil {
		// vsp.Run validates before serving; a caller that skipped it built
		// the server wrong.
		panic(err)
	}
	idx := map[string]extAction{}
	for _, ext := range exts {
		for _, a := range ext.Actions() {
			idx[a.Key()] = extAction{ext: ext, action: a}
		}
	}
	return idx
}

// routeExtensionAction is the last router: an action no built-in router took,
// served by an extension that declared it.
func (s *Server) routeExtensionAction(ctx context.Context, action, objectType, objectName string, params map[string]any) (*mcp.CallToolResult, bool, error) {
	if len(s.extActions) == 0 {
		return nil, false, nil
	}
	key := action
	if objectType != "" {
		key = action + " " + objectType
	}
	ea, ok := s.extActions[key]
	if !ok {
		return nil, false, nil
	}
	name := ea.ext.Name() + " " + key
	safety := s.adtClient.Safety()
	if ea.action.Class != mcpext.Read && safety.ReadOnly {
		return newToolResultError(fmt.Sprintf("%s is blocked: read-only mode refuses a %s action", name, ea.action.Class)), true, nil
	}
	if err := safety.CheckOperation(ea.action.Op, name); err != nil {
		return newToolResultError(err.Error()), true, nil
	}
	res, err := ea.action.Handler(ctx, serverEnv{s: s, action: ea.action, ext: ea.ext.Name()}, objectName, params)
	return res, true, err
}

// serverEnv is bound to the calling action, so checks cannot be borrowed from
// another action or omitted by its handler.
type serverEnv struct {
	s      *Server
	action mcpext.Action
	ext    string
}

// Subset of readonly_invariant_test.go's readPOSTs. Keep this list deliberately
// smaller than the built-in surface: no test runs, debug verbs or unlocks.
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

func (e serverEnv) ADT(ctx context.Context, req mcpext.Request) (*mcpext.Response, error) {
	if err := e.s.adtClient.Safety().CheckOperation(e.action.Op, "extension "+e.ext+" ADT"); err != nil {
		return nil, err
	}
	method := strings.ToUpper(strings.TrimSpace(req.Method))
	if method == "" {
		method = http.MethodGet
	}
	for k := range req.Headers {
		if !strings.EqualFold(k, "Accept") && !strings.EqualFold(k, "Content-Type") {
			return nil, fmt.Errorf("extension ADT header %q is not allowed", k)
		}
	}
	accept, contentType := "", ""
	for k, v := range req.Headers {
		switch {
		case strings.EqualFold(k, "Accept"):
			accept = v
		case strings.EqualFold(k, "Content-Type"):
			contentType = v
		}
	}
	var mutation *adt.MutationContext
	if e.action.Class == mcpext.Read {
		allowed := method == http.MethodGet || method == http.MethodHead
		if method == http.MethodPost {
			allowed = extensionReadPOSTs[req.Path] || strings.HasPrefix(req.Path, "/sap/bc/adt/abapsource/codecompletion/")
		}
		if !allowed {
			return nil, fmt.Errorf("read extension refuses ADT %s %s", method, req.Path)
		}
		if method == http.MethodPost && (req.Path == "/sap/bc/adt/datapreview/freestyle" || req.Path == "/sap/bc/adt/datapreview/ddic") {
			if err := e.s.adtClient.Safety().CheckOperation(adt.OpFreeSQL, "ExtensionDataPreview"); err != nil {
				return nil, err
			}
		}
	} else {
		if method != http.MethodGet && method != http.MethodHead {
			if req.Package != "" && e.action.Op != adt.OpCreate {
				return nil, fmt.Errorf("explicit Package is only allowed for creates; use ObjectURL for existing objects")
			}
			if req.LockHandle != "" && !req.Stateful {
				return nil, fmt.Errorf("a lock handle requires a stateful request")
			}
			mutation = &adt.MutationContext{Op: e.action.Op, OpName: "extension " + e.ext + " " + e.action.Key(), ObjectURL: req.ObjectURL, Package: req.Package, LockHandle: req.LockHandle}
			// A package lookup inside a stateful lock chain must join that session.
			// checkMutation uses LockHandle as this exact signal (#91).
			if req.Stateful && mutation.LockHandle == "" {
				mutation.LockHandle = "stateful"
			}
		}
	}
	r, err := e.s.adtClient.ExtensionRequest(ctx, method, req.Path, req.Query, accept, contentType, req.Body, req.Stateful, mutation)
	if err != nil {
		return nil, err
	}
	return &mcpext.Response{StatusCode: r.StatusCode, Headers: map[string][]string(r.Headers), Body: r.Body}, nil
}

func deniedTransportImport(fm string) bool {
	if fm == "CTS_API_IMPORT_CHANGE_REQUEST" || fm == "TMS_MGR_IMPORT_TR_REQUEST" || fm == "TMS_TP_IMPORT" {
		return true
	}
	return (strings.HasPrefix(fm, "CTS_") || strings.HasPrefix(fm, "TMS_")) && strings.Contains(fm, "_IMPORT")
}

var extensionReadFMs = map[string]bool{"RFC_PING": true, "RFC_SYSTEM_INFO": true, "RFC_GET_FUNCTION_INTERFACE": true, "DDIF_FIELDINFO_GET": true, "RFC_READ_TABLE": true}

func (e serverEnv) RFC(ctx context.Context, fm string, params map[string]any) (map[string]any, error) {
	fm = strings.ToUpper(strings.TrimSpace(fm))
	if deniedTransportImport(fm) {
		return nil, fmt.Errorf("transport import %s is never run by vsp", fm)
	}
	if fm == "" {
		return nil, fmt.Errorf("function module name is required")
	}
	if err := e.s.adtClient.Safety().CheckOperation(e.action.Op, "extension "+e.ext+" RFC "+fm); err != nil {
		return nil, err
	}
	if e.action.Class == mcpext.Read {
		if !extensionReadFMs[fm] {
			return nil, fmt.Errorf("read extension refuses RFC %s", fm)
		}
		if fm == "RFC_READ_TABLE" && hasRFCOptions(params) {
			if err := e.s.adtClient.Safety().CheckOperation(adt.OpFreeSQL, "ExtensionRFCReadTable"); err != nil {
				return nil, err
			}
		}
	}
	c, release, err := e.s.rfcClientFor(ctx, map[string]any{})
	if err != nil {
		return nil, err
	}
	defer release()
	r, err := c.Call(ctx, fm, params)
	if err != nil {
		return nil, err
	}
	b, err := json.Marshal(r)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	decoder := json.NewDecoder(strings.NewReader(string(b)))
	decoder.UseNumber()
	err = decoder.Decode(&out)
	return out, err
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

func (e serverEnv) RunJob(ctx context.Context, job mcpext.JobRequest) (*mcpext.JobResult, error) {
	if e.action.Class != mcpext.Execute {
		return nil, fmt.Errorf("RunJob requires an execute action")
	}
	if err := e.s.adtClient.Safety().CheckOperation(adt.OpWorkflow, "ExtensionRunJob"); err != nil {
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
	r, err := saprfc.RunReportWith(ctx, c, saprfc.ReportRequest{Report: job.Report, JobName: job.JobName, Variant: job.Variant, Params: params, Wait: job.Wait})
	if r == nil {
		return nil, err
	}
	out := &mcpext.JobResult{Report: r.Report, JobName: r.JobName, JobCount: r.JobCount, Status: r.Status, StatusFor: r.StatusFor, Spool: r.Spool, Started: r.Started, SpoolTruncated: r.SpoolTruncated}
	for _, line := range r.JobLog {
		out.JobLog = append(out.JobLog, mcpext.JobLogEntry{Date: line.Date, Time: line.Time, Type: line.Type, ID: line.ID, No: line.No, Text: line.Text, Program: line.Program})
	}
	return out, err
}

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

// extensionHelp answers SAP(action="help", target=<extension name>).
func (s *Server) extensionHelp(target string) (*mcp.CallToolResult, bool) {
	target = strings.TrimSpace(target)
	if target == "" {
		return nil, false
	}
	for _, ext := range s.config.Extensions {
		if !strings.EqualFold(ext.Name(), target) {
			continue
		}
		var sb strings.Builder
		sb.WriteString(strings.TrimRight(ext.Help(), "\n"))
		sb.WriteString("\n\nActions (extension " + ext.Name() + "):\n")
		for _, line := range extensionActionLines(ext) {
			sb.WriteString("  " + line + "\n")
		}
		return mcp.NewToolResultText(sb.String()), true
	}
	return nil, false
}

// extensionsHelpSuffix lists the extensions under the general help. Empty
// without extensions, so the release binary's help is unchanged.
func (s *Server) extensionsHelpSuffix() string {
	if len(s.config.Extensions) == 0 {
		return ""
	}
	var names []string
	for _, ext := range s.config.Extensions {
		names = append(names, ext.Name())
	}
	sort.Strings(names)
	return "\n\nExtensions: " + strings.Join(names, ", ") +
		` — SAP(action="help", target="<name>") for each.`
}

// withHelpSuffix appends suffix to the general help (no target); any other
// help, and a help without extensions, comes back unchanged.
func withHelpSuffix(res *mcp.CallToolResult, target, suffix string) *mcp.CallToolResult {
	if suffix == "" || strings.TrimSpace(target) != "" || res == nil || len(res.Content) == 0 {
		return res
	}
	if text, ok := res.Content[0].(mcp.TextContent); ok {
		text.Text += suffix
		res.Content[0] = text
	}
	return res
}

func extensionActionLines(ext mcpext.Extension) []string {
	var out []string
	for _, a := range ext.Actions() {
		target := ""
		if a.Type != "" {
			target = fmt.Sprintf(`, target="%s <name>"`, a.Type)
		}
		out = append(out, fmt.Sprintf(`SAP(action="%s"%s)   %s`, a.Action, target, a.Class))
	}
	sort.Strings(out)
	return out
}
