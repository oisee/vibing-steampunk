// Package mcp provides the MCP server implementation for ABAP ADT tools.
// handlers_source.go contains handlers for source code operations
// (GetSource, WriteSource, GrepObjects, GrepPackages, ImportFromFile, ExportToFile).
package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/oisee/vibing-steampunk/pkg/adt"
	"github.com/oisee/vibing-steampunk/pkg/ctxcomp"
)

// routeSourceAction routes "read" for GetSource and "edit" for WriteSource/EditSource.
func (s *Server) routeSourceAction(ctx context.Context, action, objectType, objectName string, params map[string]any) (*mcp.CallToolResult, bool, error) {
	if action == "read" {
		// GetSource covers: CLAS, PROG, INTF, FUNC, FUGR, INCL, DDLS, BDEF, SRVD, SRVB, MSAG, VIEW, ENHO
		switch objectType {
		case "CLAS", "PROG", "INTF", "FUNC", "FUGR", "INCL", "DDLS", "DDLX", "BDEF", "SRVD", "SRVB", "MSAG", "VIEW", "ENHO":
			args := map[string]any{
				"object_type": objectType,
				"name":        objectName,
			}
			if v := getStringParam(params, "parent"); v != "" {
				args["parent"] = v
			}
			if v := getStringParam(params, "include"); v != "" {
				args["include"] = v
			}
			if v := getStringParam(params, "method"); v != "" {
				args["method"] = v
			}
			if v, ok := getBoolParam(params, "include_context"); ok {
				args["include_context"] = v
			}
			if v, ok := getBoolParam(params, "include_hash"); ok {
				args["include_hash"] = v
			}
			if v, ok := getBoolParam(params, "summary"); ok {
				args["summary"] = v
			}
			if v := getStringParam(params, "if_none_match"); v != "" {
				args["if_none_match"] = v
			}
			if v, ok := getFloatParam(params, "max_deps"); ok {
				args["max_deps"] = v
			}
			return s.callHandler(ctx, s.handleGetSource, args)
		}
		if adt.IsAFFType(objectType) && objectName != "" {
			source, err := s.adtClient.GetAFFSource(ctx, objectType, objectName)
			if err != nil {
				return newToolResultError(err.Error()), true, nil
			}
			return mcp.NewToolResultText(source), true, nil
		}
	}

	if action == "edit" {
		// High-level WriteSource
		switch objectType {
		case "CLAS", "PROG", "INTF", "FUNC", "INCL", "DDLS", "DDLX", "BDEF", "SRVD", "MSAG", "TABL":
			if src := getStringParam(params, "source"); src != "" {
				args := map[string]any{
					"object_type": objectType,
					"name":        objectName,
					"source":      src,
				}
				if v := getStringParam(params, "mode"); v != "" {
					args["mode"] = v
				}
				if v := getStringParam(params, "description"); v != "" {
					args["description"] = v
				}
				if v := getStringParam(params, "package"); v != "" {
					args["package"] = v
				}
				if v := getStringParam(params, "test_source"); v != "" {
					args["test_source"] = v
				}
				if v := getStringParam(params, "transport"); v != "" {
					args["transport"] = v
				}
				if v := getStringParam(params, "method"); v != "" {
					args["method"] = v
				}
				if v := getStringParam(params, "expected_source_hash"); v != "" {
					args["expected_source_hash"] = v
				}
				// CLAS only: the include to write instead of the main source.
				// Forwarded, never dropped, so WriteSource can route it or
				// refuse it (#242).
				if v := getStringParam(params, "include"); v != "" {
					args["include"] = v
				}
				// FUNC only: the group, when the caller happens to know it.
				if v := getStringParam(params, "parent"); v != "" {
					args["parent"] = v
				}
				// The call's budget; longCall reads and checks it.
				if v, ok := params["timeout"]; ok {
					args["timeout"] = v
				}
				return s.callHandler(ctx, s.handleWriteSource, args)
			}
		case "EDITSOURCE":
			// Surgical edit via EditSource
			args := map[string]any{}
			for k, v := range params {
				args[k] = v
			}
			return s.callHandler(ctx, s.handleEditSource, args)
		}
	}

	return nil, false, nil
}

// registerGetSource registers the unified GetSource tool
func (s *Server) registerGetSource() {
	s.mcpServer.AddTool(mcp.NewTool("GetSource",
		mcp.WithDescription("Unified tool for reading ABAP source code across different object types. Replaces GetProgram, GetClass, GetInterface, GetFunction, GetInclude, GetFunctionGroup, GetClassInclude."),
		mcp.WithString("object_type",
			mcp.Required(),
			mcp.Description("Object type: PROG (program), CLAS (class), INTF (interface), FUNC (function module), FUGR (function group), INCL (include), DDLS (CDS DDL source), DDLX (CDS metadata extension), VIEW (DDIC view), BDEF (behavior definition), SRVD (service definition), SRVB (service binding), MSAG (message class)"),
		),
		mcp.WithString("name",
			mcp.Required(),
			mcp.Description("Object name (e.g., program name, class name, function module name)"),
		),
		mcp.WithString("parent",
			mcp.Description("Function group name (required only for FUNC type)"),
		),
		mcp.WithString("include",
			mcp.Description("Class include type for CLAS: definitions, implementations, macros, testclasses (optional)"),
		),
		mcp.WithString("method",
			mcp.Description("Method name for CLAS only: returns only the METHOD...ENDMETHOD block for the specified method (optional)"),
		),
		mcp.WithBoolean("include_context",
			mcp.Description("Append compressed dependency context showing public API contracts of referenced classes/interfaces/FMs (default: true). Set to false to get raw source only."),
		),
		mcp.WithNumber("max_deps",
			mcp.Description("Maximum dependencies to resolve when include_context=true (default: 20)"),
		),
		mcp.WithBoolean("include_hash",
			mcp.Description("Return JSON with the raw source, its sourceHash for a guarded later write, and its sha256 for a later if_none_match. Default false preserves the text response."),
		),
		mcp.WithBoolean("summary",
			mcp.Description("Return JSON metadata instead of the source: objectType, name, uri, lines, bytes, sha256 (hex SHA-256 of the exact source text, not normalised) and sourceHash. Same single read, no body, no dependency context."),
		),
		mcp.WithString("if_none_match",
			mcp.Description("The sha256 of a source read earlier (from summary=true). If the source still has it, return a one-line \"unchanged: source sha256 ...\" instead of the body; otherwise the normal read. Compares the object's own source only, not the dependency context."),
		),
	), s.handleGetSource)
}

// registerWriteSource registers the unified WriteSource tool
func (s *Server) registerWriteSource() {
	s.mcpServer.AddTool(mcp.NewTool("WriteSource",
		mcp.WithDescription("Unified tool for writing ABAP source code with automatic create/update detection. Supports PROG, CLAS, INTF, INCL, and RAP types (DDLS, DDLX, BDEF, SRVD)."),
		mcp.WithString("object_type",
			mcp.Required(),
			mcp.Description("Object type: PROG (program), CLAS (class), INTF (interface), INCL (include), DDLS (CDS view), DDLX (CDS metadata extension), BDEF (behavior definition), SRVD (service definition)"),
		),
		mcp.WithString("name",
			mcp.Required(),
			mcp.Description("Object name"),
		),
		mcp.WithString("source",
			mcp.Required(),
			mcp.Description("ABAP source code"),
		),
		mcp.WithString("mode",
			mcp.Description("Operation mode: upsert (default, auto-detect), create (new only), update (existing only)"),
		),
		mcp.WithString("description",
			mcp.Description("Object description (required for create mode)"),
		),
		mcp.WithString("package",
			mcp.Description("Package name (required for create mode)"),
		),
		mcp.WithString("test_source",
			mcp.Description("Test source code for CLAS (auto-creates test include and runs tests)"),
		),
		mcp.WithString("transport",
			mcp.Description("Transport request number"),
		),
		mcp.WithString("method",
			mcp.Description("For CLAS only: update only this method (source must be METHOD...ENDMETHOD block). Method must already exist in the class."),
		),
		mcp.WithString("expected_source_hash",
			mcp.Description("Optional sourceHash returned by GetSource(include_hash=true). After locking, refuse the write if SAP source has changed."),
		),
		mcp.WithString("include",
			mcp.Description("For CLAS only: write this include of an existing class instead of the main source: definitions, implementations, macros, testclasses (created if missing). Any other name is refused."),
		),
		mcp.WithNumber("timeout",
			mcp.Description(callTimeoutDescription),
		),
	), s.handleWriteSource)
}

// handleGetSource handles the unified GetSource tool call
func (s *Server) handleGetSource(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	objectType, ok := request.GetArguments()["object_type"].(string)
	if !ok || objectType == "" {
		return newToolResultError("object_type is required"), nil
	}

	name, ok := request.GetArguments()["name"].(string)
	if !ok || name == "" {
		return newToolResultError("name is required"), nil
	}

	parent, _ := request.GetArguments()["parent"].(string)
	include, _ := request.GetArguments()["include"].(string)
	method, _ := request.GetArguments()["method"].(string)

	opts := &adt.GetSourceOptions{
		Parent:  parent,
		Include: include,
		Method:  method,
	}

	summary, _ := request.GetArguments()["summary"].(bool)
	ifNoneMatch := ""
	if v, _ := request.GetArguments()["if_none_match"].(string); strings.TrimSpace(v) != "" {
		// Checked before the read: a malformed digest costs no round trip.
		d, err := adt.ParseIfNoneMatch(v)
		if err != nil {
			return newToolResultError(err.Error()), nil
		}
		ifNoneMatch = d
	}

	readCtx := ctx
	if summary || ifNoneMatch != "" {
		// The point of both is the current state: a cached body up to the
		// cache TTL old would say "unchanged" about an object another
		// client changed. This read goes to SAP and refreshes the cache.
		readCtx = adt.WithFreshReads(ctx)
	}
	rawSource, readURI, err := s.adtClient.GetSourceWithURI(readCtx, objectType, name, opts)
	if err != nil {
		return newToolResultError(fmt.Sprintf("GetSource failed: %v", err)), nil
	}

	// Append dependency context (default: true, set include_context=false to disable)
	includeContext := true
	if ic, ok := request.GetArguments()["include_context"].(bool); ok {
		includeContext = ic
	}

	// Summary and if_none_match answer from the text just read, before the
	// dependency context, which would cost a round trip per dependency. So
	// if_none_match compares the object's own source only, never the
	// context, and its answer says so.
	if summary || ifNoneMatch != "" {
		sum := adt.SummarizeSource(objectType, name, opts, readURI, rawSource)
		unchanged := ifNoneMatch != "" && ifNoneMatch == sum.SHA256
		if summary {
			if ifNoneMatch != "" {
				sum.Unchanged = &unchanged
			}
			output, _ := json.MarshalIndent(sum, "", "  ")
			return mcp.NewToolResultText(string(output)), nil
		}
		if unchanged {
			return mcp.NewToolResultText(adt.SourceUnchangedText(sum, includeContext)), nil
		}
	}
	source := rawSource
	contextPrologue := ""

	if includeContext {
		maxDeps := 20
		if md, ok := request.GetArguments()["max_deps"].(float64); ok && md > 0 {
			maxDeps = int(md)
		}

		provider := ctxcomp.NewMultiSourceProvider("", &adtSourceAdapter{server: s})
		compressor := ctxcomp.NewCompressor(provider, maxDeps)
		result, err := compressor.Compress(ctx, rawSource, name, objectType)
		if err == nil && result.Prologue != "" {
			contextPrologue = result.Prologue +
				fmt.Sprintf("\n* Context stats: %d deps found, %d resolved, %d failed",
					result.Stats.DepsFound, result.Stats.DepsResolved, result.Stats.DepsFailed)
			source = rawSource + "\n\n" + contextPrologue
		}
	}

	if includeHash, _ := request.GetArguments()["include_hash"].(bool); includeHash {
		payload := map[string]string{
			"source":     rawSource,
			"sourceHash": adt.SourceHash(rawSource),
			// The digest if_none_match takes, so a full read can be
			// followed by cheap "has it changed?" reads.
			"sha256": adt.SourceSHA256(rawSource),
		}
		if contextPrologue != "" {
			payload["context"] = contextPrologue
		}
		output, _ := json.MarshalIndent(payload, "", "  ")
		return mcp.NewToolResultText(string(output)), nil
	}

	return mcp.NewToolResultText(source), nil
}

// handleWriteSource handles the unified WriteSource tool call. It is a long
// call: the PUT of a large source and its activation can run past the
// client's 60s per-request timeout, and the call's budget (params.timeout or
// --call-timeout) is what bounds them instead.
func (s *Server) handleWriteSource(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	return s.longCall(ctx, request, "WriteSource", s.writeSource)
}

// writeSource is handleWriteSource without the call budget (see longCall).
func (s *Server) writeSource(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	objectType, ok := request.GetArguments()["object_type"].(string)
	if !ok || objectType == "" {
		return newToolResultError("object_type is required"), nil
	}

	name, ok := request.GetArguments()["name"].(string)
	if !ok || name == "" {
		return newToolResultError("name is required"), nil
	}

	source, ok := request.GetArguments()["source"].(string)
	if !ok || source == "" {
		return newToolResultError("source is required"), nil
	}

	mode, _ := request.GetArguments()["mode"].(string)
	description, _ := request.GetArguments()["description"].(string)
	packageName, _ := request.GetArguments()["package"].(string)
	testSource, _ := request.GetArguments()["test_source"].(string)
	transport, _ := request.GetArguments()["transport"].(string)
	method, _ := request.GetArguments()["method"].(string)
	parent, _ := request.GetArguments()["parent"].(string)
	expectedSourceHash, _ := request.GetArguments()["expected_source_hash"].(string)
	include, _ := request.GetArguments()["include"].(string)

	opts := &adt.WriteSourceOptions{
		Description:        description,
		Package:            packageName,
		Parent:             parent,
		TestSource:         testSource,
		Transport:          transport,
		Method:             method,
		ExpectedSourceHash: expectedSourceHash,
		Include:            include,
	}

	if mode != "" {
		opts.Mode = adt.WriteSourceMode(mode)
	}

	result, err := s.adtClient.WriteSource(ctx, objectType, name, source, opts)
	if err != nil {
		return newToolResultError(fmt.Sprintf("WriteSource failed: %v", err)), nil
	}
	if err := adt.WriteSourceResultError(result); err != nil {
		// Fail closed, but do not throw away the diagnosis with the verdict.
		// The commonest way for this to fail is a syntax error, and
		// result.SyntaxErrors carries the line, offset and text the caller
		// needs to fix it. Returning only the message would hand an agent
		// "Source has syntax errors - not saved" and nothing to act on.
		payload, _ := json.MarshalIndent(result, "", "  ")
		return newToolResultError(fmt.Sprintf("%v\n\n%s", err, payload)), nil
	}

	output, _ := json.MarshalIndent(result, "", "  ")
	res := mcp.NewToolResultText(string(output))
	if t := strings.ToUpper(objectType); t == "PROG" || t == "PROG/P" || t == "PROGRAM" {
		res = withHint(res, s.textPoolHint(ctx, adt.TextPoolTarget{Type: "PROG", Name: name}, source))
	}
	return res, nil
}

// registerGrepObjects registers the unified GrepObjects tool
func (s *Server) registerGrepObjects() {
	s.mcpServer.AddTool(mcp.NewTool("GrepObjects",
		mcp.WithDescription("Unified tool for searching regex patterns in single or multiple ABAP objects. Replaces GrepObject."),
		mcp.WithArray("object_urls",
			mcp.Required(),
			mcp.Description("Array of ADT object URLs to search (e.g., [\"/sap/bc/adt/programs/programs/ZTEST\"])"),
			mcp.Items(map[string]interface{}{"type": "string"}),
		),
		mcp.WithString("pattern",
			mcp.Required(),
			mcp.Description("Regular expression pattern (Go regexp syntax)"),
		),
		mcp.WithBoolean("case_insensitive",
			mcp.Description("If true, perform case-insensitive matching (default: false)"),
		),
		mcp.WithNumber("context_lines",
			mcp.Description("Number of context lines before/after each match (default: 0)"),
		),
	), s.handleGrepObjects)
}

// registerGrepPackages registers the unified GrepPackages tool
func (s *Server) registerGrepPackages() {
	s.mcpServer.AddTool(mcp.NewTool("GrepPackages",
		mcp.WithDescription("Unified tool for searching regex patterns across single or multiple packages with optional recursive subpackage search. Replaces GrepPackage."),
		mcp.WithArray("packages",
			mcp.Required(),
			mcp.Description("Array of package names to search (e.g., [\"$TMP\"], [\"Z\"] for namespace search)"),
			mcp.Items(map[string]interface{}{"type": "string"}),
		),
		mcp.WithBoolean("include_subpackages",
			mcp.Description("If true, recursively search all subpackages (default: false). Enables namespace-wide searches."),
		),
		mcp.WithString("pattern",
			mcp.Required(),
			mcp.Description("Regular expression pattern (Go regexp syntax)"),
		),
		mcp.WithBoolean("case_insensitive",
			mcp.Description("If true, perform case-insensitive matching (default: false)"),
		),
		mcp.WithArray("object_types",
			mcp.Description("Filter by object types (e.g., [\"CLAS/OC\", \"PROG/P\"]). Empty = search all types."),
			mcp.Items(map[string]interface{}{"type": "string"}),
		),
		mcp.WithNumber("max_results",
			mcp.Description("Maximum number of matching objects to return (0 = unlimited, default: 0)"),
		),
	), s.handleGrepPackages)
}

// registerImportFromFile registers the ImportFromFile tool (alias for DeployFromFile)
func (s *Server) registerImportFromFile() {
	s.mcpServer.AddTool(mcp.NewTool("ImportFromFile",
		mcp.WithDescription("Import ABAP object from local file into SAP system. Auto-detects object type from file extension, creates or updates, activates. Supports: programs, includes, classes (with includes), interfaces, function groups/modules, CDS views (DDLS), behavior definitions (BDEF), service definitions (SRVD). For class includes (.clas.testclasses.abap, .clas.locals_def.abap, etc.), the parent class must exist."),
		mcp.WithString("file_path",
			mcp.Required(),
			mcp.Description("Absolute path to ABAP source file. Supported extensions: .prog.abap, .incl.abap, .clas.abap, .clas.testclasses.abap, .clas.locals_def.abap, .clas.locals_imp.abap, .intf.abap, .fugr.abap, .func.abap, .ddls.asddls, .bdef.asbdef, .srvd.srvdsrv"),
		),
		mcp.WithString("package_name",
			mcp.Description("Target package name (required for new objects, not needed for class includes)"),
		),
		mcp.WithString("transport",
			mcp.Description("Transport request number"),
		),
		mcp.WithString("expected_source_hash",
			mcp.Description("Optional sourceHash returned by GetSource(include_hash=true). Refuse an existing-object import if SAP source has changed."),
		),
		mcp.WithNumber("timeout",
			mcp.Description(callTimeoutDescription),
		),
	), s.handleDeployFromFile) // Reuse existing handler
}

// registerExportToFile registers the ExportToFile tool (alias for SaveToFile)
func (s *Server) registerExportToFile() {
	s.mcpServer.AddTool(mcp.NewTool("ExportToFile",
		mcp.WithDescription("Export ABAP object from SAP system to local file. Saves source code with appropriate file extension. Supports: programs, includes, classes (with includes), interfaces, function groups/modules, CDS views (DDLS), behavior definitions (BDEF), service definitions (SRVD). For classes, use 'include' parameter to export specific includes (testclasses, definitions, implementations, macros)."),
		mcp.WithString("object_type",
			mcp.Required(),
			mcp.Description("Object type: PROG, INCL, CLAS, INTF, FUGR, FUNC, DDLS, BDEF, SRVD"),
		),
		mcp.WithString("object_name",
			mcp.Required(),
			mcp.Description("Object name"),
		),
		mcp.WithString("output_dir",
			mcp.Required(),
			mcp.Description("Output directory path (must exist)"),
		),
		mcp.WithString("include",
			mcp.Description("For CLAS only: include type to export. Values: main (default), testclasses, definitions, implementations, macros. Creates abapGit-compatible files (.clas.testclasses.abap, .clas.locals_def.abap, etc.)"),
		),
		mcp.WithString("parent",
			mcp.Description("Function group name (required for FUNC type)"),
		),
	), s.handleSaveToFile) // Reuse existing handler
}

// handleGrepObjects handles the unified GrepObjects tool call
func (s *Server) handleGrepObjects(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	objectURLsRaw, ok := request.GetArguments()["object_urls"].([]interface{})
	if !ok || len(objectURLsRaw) == 0 {
		return newToolResultError("object_urls array is required"), nil
	}

	// Convert []interface{} to []string
	objectURLs := make([]string, len(objectURLsRaw))
	for i, v := range objectURLsRaw {
		if s, ok := v.(string); ok {
			objectURLs[i] = s
		} else {
			return newToolResultError(fmt.Sprintf("object_urls[%d] must be a string", i)), nil
		}
	}

	pattern, ok := request.GetArguments()["pattern"].(string)
	if !ok || pattern == "" {
		return newToolResultError("pattern is required"), nil
	}

	caseInsensitive := false
	if ci, ok := request.GetArguments()["case_insensitive"].(bool); ok {
		caseInsensitive = ci
	}

	contextLines := 0
	if cl, ok := request.GetArguments()["context_lines"].(float64); ok {
		contextLines = int(cl)
	}

	result, err := s.adtClient.GrepObjects(ctx, objectURLs, pattern, caseInsensitive, contextLines)
	if err != nil {
		return newToolResultError(fmt.Sprintf("GrepObjects failed: %v", err)), nil
	}

	output, _ := json.MarshalIndent(result, "", "  ")
	return mcp.NewToolResultText(string(output)), nil
}

// handleGrepPackages handles the unified GrepPackages tool call
func (s *Server) handleGrepPackages(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	packagesRaw, ok := request.GetArguments()["packages"].([]interface{})
	if !ok || len(packagesRaw) == 0 {
		return newToolResultError("packages array is required"), nil
	}

	// Convert []interface{} to []string
	packages := make([]string, len(packagesRaw))
	for i, v := range packagesRaw {
		if s, ok := v.(string); ok {
			packages[i] = s
		} else {
			return newToolResultError(fmt.Sprintf("packages[%d] must be a string", i)), nil
		}
	}

	includeSubpackages := false
	if is, ok := request.GetArguments()["include_subpackages"].(bool); ok {
		includeSubpackages = is
	}

	pattern, ok := request.GetArguments()["pattern"].(string)
	if !ok || pattern == "" {
		return newToolResultError("pattern is required"), nil
	}

	caseInsensitive := false
	if ci, ok := request.GetArguments()["case_insensitive"].(bool); ok {
		caseInsensitive = ci
	}

	var objectTypes []string
	if ot, ok := request.GetArguments()["object_types"].([]interface{}); ok {
		objectTypes = make([]string, len(ot))
		for i, v := range ot {
			if s, ok := v.(string); ok {
				objectTypes[i] = s
			}
		}
	}

	maxResults := 0
	if mr, ok := request.GetArguments()["max_results"].(float64); ok {
		maxResults = int(mr)
	}

	result, err := s.adtClient.GrepPackages(ctx, packages, includeSubpackages, pattern, caseInsensitive, objectTypes, maxResults)
	if err != nil {
		return newToolResultError(fmt.Sprintf("GrepPackages failed: %v", err)), nil
	}

	output, _ := json.MarshalIndent(result, "", "  ")
	return mcp.NewToolResultText(string(output)), nil
}
