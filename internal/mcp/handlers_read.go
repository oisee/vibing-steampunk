// Package mcp provides the MCP server implementation for ABAP ADT tools.
// handlers_read.go contains handlers for read operations (GetProgram, GetClass, GetTable, etc.)
package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"

	"github.com/mark3labs/mcp-go/mcp"

	"github.com/oisee/vibing-steampunk/pkg/adt"
)

// routeReadAction routes "read" and "query" actions for object metadata and table contents.
func (s *Server) routeReadAction(ctx context.Context, action, objectType, objectName string, params map[string]any) (*mcp.CallToolResult, bool, error) {
	if action == "read" {
		switch objectType {
		case "PROG":
			return s.callHandler(ctx, s.handleGetProgram, map[string]any{"program_name": objectName})
		case "CLAS":
			return s.callHandler(ctx, s.handleGetClass, map[string]any{"class_name": objectName})
		case "INTF":
			return s.callHandler(ctx, s.handleGetInterface, map[string]any{"interface_name": objectName})
		case "FUNC":
			return s.callHandler(ctx, s.handleGetFunction, map[string]any{
				"function_name":  objectName,
				"function_group": getStringParam(params, "parent"),
			})
		case "FUGR":
			return s.callHandler(ctx, s.handleGetFunctionGroup, map[string]any{"function_group": objectName})
		case "INCL":
			return s.callHandler(ctx, s.handleGetInclude, map[string]any{"include_name": objectName})
		case "TABL":
			return s.callHandler(ctx, s.handleGetTable, map[string]any{"table_name": objectName})
		case "DEVC":
			args := map[string]any{"package_name": objectName}
			if v, ok := getBoolParam(params, "inventory"); ok {
				args["inventory"] = v
			}
			return s.callHandler(ctx, s.handleGetPackage, args)
		case "ENHANCEMENT_OPTIONS":
			return s.callHandler(ctx, s.handleEnhancementOptions, params)
		case "IDOC":
			return s.callHandler(ctx, s.handleReadIDoc, withIDocNumber(params, objectName))
		case "MSAG":
			return s.callHandler(ctx, s.handleGetMessages, map[string]any{"message_class": objectName})
		case "TRAN":
			return s.callHandler(ctx, s.handleGetTransaction, map[string]any{"transaction_name": objectName})
		case "TYPE_INFO":
			return s.callHandler(ctx, s.handleGetTypeInfo, map[string]any{"type_name": objectName})
		case "STRUCT":
			return s.callHandler(ctx, s.handleGetStructure, map[string]any{"structure_name": objectName})
		case "CDS_DEPS":
			args := map[string]any{"ddls_name": objectName}
			if v := getStringParam(params, "dependency_level"); v != "" {
				args["dependency_level"] = v
			}
			if v, ok := getBoolParam(params, "with_associations"); ok {
				args["with_associations"] = v
			}
			if v := getStringParam(params, "context_package"); v != "" {
				args["context_package"] = v
			}
			return s.callHandler(ctx, s.handleGetCDSDependencies, args)
		case "CDS_IMPACT":
			return s.callHandler(ctx, s.handleGetCDSImpactAnalysis, map[string]any{"view_name": objectName})
		case "CDS_ELEMENTS":
			return s.callHandler(ctx, s.handleGetCDSElementInfo, map[string]any{"view_name": objectName})
		case "TABL_CONTENTS":
			args := map[string]any{"table_name": objectName}
			if v, ok := getFloatParam(params, "max_rows"); ok {
				args["max_rows"] = v
			}
			if v, ok := getBoolParam(params, "all_rows"); ok {
				args["all_rows"] = v
			}
			if v := getStringParam(params, "sql_query"); v != "" {
				args["sql_query"] = v
			}
			if v, ok := params["format"]; ok {
				args["format"] = v
			}
			return s.callHandler(ctx, s.handleGetTableContents, args)
		case "COVERAGE":
			args := map[string]any{"object_url": objectName}
			if v, ok := getBoolParam(params, "include_dangerous"); ok {
				args["include_dangerous"] = v
			}
			if v, ok := getBoolParam(params, "include_long"); ok {
				args["include_long"] = v
			}
			return s.callHandler(ctx, s.handleGetCodeCoverage, args)
		case "CHECK_RUN":
			return s.callHandler(ctx, s.handleGetCheckRunResults, map[string]any{"check_run_id": objectName})
		case "API_STATE":
			return s.callHandler(ctx, s.handleGetAPIReleaseState, map[string]any{"object_uri": objectName})
		}
	}

	if action == "query" {
		// `sql` is what the CLI flag is called and what a caller writes first;
		// accepting only `sql_query` sent that call down the chain to "no
		// handler found for action=query", which is not true of any build.
		sqlQuery := firstParam(params, "sql_query", "sql", "query", "statement")
		// A table named as the target, with no SQL, is the other thing a
		// caller plainly means: target="SQL T000", target="TABL T000", or the
		// bare target="T000".
		tableName := ""
		switch {
		case objectType == "SQL" || objectType == "TABL":
			tableName = objectName
		case objectType != "" && objectType != "TABL_CONTENTS" && objectName == "":
			tableName = objectType
		}
		switch objectType {
		case "TABL_CONTENTS":
			args := map[string]any{"table_name": objectName}
			if v, ok := params["format"]; ok {
				args["format"] = v
			}
			if v, ok := getFloatParam(params, "max_rows"); ok {
				args["max_rows"] = v
			}
			if v, ok := getBoolParam(params, "all_rows"); ok {
				args["all_rows"] = v
			}
			if sqlQuery != "" {
				args["sql_query"] = sqlQuery
			}
			return s.callHandler(ctx, s.handleGetTableContents, args)
		case "SQL", "":
			if sqlQuery != "" {
				args := map[string]any{"sql_query": sqlQuery}
				if v, ok := getFloatParam(params, "max_rows"); ok {
					args["max_rows"] = v
				}
				if v, ok := getBoolParam(params, "all_rows"); ok {
					args["all_rows"] = v
				}
				if v, ok := params["format"]; ok {
					args["format"] = v
				}
				return s.callHandler(ctx, s.handleRunQuery, args)
			}
		}
		if tableName != "" {
			args := map[string]any{"table_name": tableName}
			if v, ok := getFloatParam(params, "max_rows"); ok {
				args["max_rows"] = v
			}
			if v, ok := getBoolParam(params, "all_rows"); ok {
				args["all_rows"] = v
			}
			if v, ok := params["format"]; ok {
				args["format"] = v
			}
			if sqlQuery != "" {
				args["sql_query"] = sqlQuery
			}
			return s.callHandler(ctx, s.handleGetTableContents, args)
		}
		// The action was recognised. Saying so is the whole point: the chain
		// would otherwise report that action="query" does not exist.
		return needParams("query", params,
			[]string{"sql_query (or sql)", "target=\"TABL_CONTENTS <table>\""},
			`SAP(action="query", params={"sql": "SELECT * FROM T000"})
  SAP(action="query", target="TABL_CONTENTS T000", params={"max_rows": 50})`), true, nil
	}

	return nil, false, nil
}

// --- Read Handlers ---

func (s *Server) handleGetProgram(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	programName, ok := request.GetArguments()["program_name"].(string)
	if !ok || programName == "" {
		return newToolResultError("program_name is required"), nil
	}

	source, err := s.adtClient.GetProgram(ctx, programName)
	if err != nil {
		return newToolResultError(fmt.Sprintf("Failed to get program: %v", err)), nil
	}

	return mcp.NewToolResultText(source), nil
}

func (s *Server) handleGetClass(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	className, ok := request.GetArguments()["class_name"].(string)
	if !ok || className == "" {
		return newToolResultError("class_name is required"), nil
	}

	source, err := s.adtClient.GetClassSource(ctx, className)
	if err != nil {
		return newToolResultError(fmt.Sprintf("Failed to get class: %v", err)), nil
	}

	return mcp.NewToolResultText(source), nil
}

func (s *Server) handleGetInterface(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	interfaceName, ok := request.GetArguments()["interface_name"].(string)
	if !ok || interfaceName == "" {
		return newToolResultError("interface_name is required"), nil
	}

	source, err := s.adtClient.GetInterface(ctx, interfaceName)
	if err != nil {
		return newToolResultError(fmt.Sprintf("Failed to get interface: %v", err)), nil
	}

	return mcp.NewToolResultText(source), nil
}

func (s *Server) handleGetFunction(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	functionName, ok := request.GetArguments()["function_name"].(string)
	if !ok || functionName == "" {
		return newToolResultError("function_name is required"), nil
	}

	functionGroup, ok := request.GetArguments()["function_group"].(string)
	if !ok || functionGroup == "" {
		return newToolResultError("function_group is required"), nil
	}

	source, err := s.adtClient.GetFunction(ctx, functionName, functionGroup)
	if err != nil {
		return newToolResultError(fmt.Sprintf("Failed to get function: %v", err)), nil
	}

	return mcp.NewToolResultText(source), nil
}

func (s *Server) handleGetFunctionGroup(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	groupName, ok := request.GetArguments()["function_group"].(string)
	if !ok || groupName == "" {
		return newToolResultError("function_group is required"), nil
	}

	fg, err := s.adtClient.GetFunctionGroup(ctx, groupName)
	if err != nil {
		return newToolResultError(fmt.Sprintf("Failed to get function group: %v", err)), nil
	}

	result, _ := json.MarshalIndent(fg, "", "  ")
	return mcp.NewToolResultText(string(result)), nil
}

func (s *Server) handleGetInclude(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	includeName, ok := request.GetArguments()["include_name"].(string)
	if !ok || includeName == "" {
		return newToolResultError("include_name is required"), nil
	}

	source, err := s.adtClient.GetInclude(ctx, includeName)
	if err != nil {
		return newToolResultError(fmt.Sprintf("Failed to get include: %v", err)), nil
	}

	return mcp.NewToolResultText(source), nil
}

func (s *Server) handleGetTable(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	tableName, ok := request.GetArguments()["table_name"].(string)
	if !ok || tableName == "" {
		return newToolResultError("table_name is required"), nil
	}

	source, err := s.adtClient.GetTable(ctx, tableName)
	if err != nil {
		return newToolResultError(fmt.Sprintf("Failed to get table: %v", err)), nil
	}

	return mcp.NewToolResultText(source), nil
}

func (s *Server) handleGetTableContents(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	tableName, ok := request.GetArguments()["table_name"].(string)
	if !ok || tableName == "" {
		return newToolResultError("table_name is required"), nil
	}

	requested := 0
	if mr, ok := request.GetArguments()["max_rows"].(float64); ok {
		requested = int(mr)
	}
	allRows, _ := request.GetArguments()["all_rows"].(bool)
	maxRows := adt.ResolveRowLimit(allRows, requested)
	if os.Getenv("VSP_DEBUG") == "true" {
		fmt.Fprintf(os.Stderr, "[DEBUG] GetTableContents: requested=%d allRows=%v -> maxRows=%d\n", requested, allRows, maxRows)
	}

	sqlQuery := ""
	if sq, ok := request.GetArguments()["sql_query"].(string); ok {
		sqlQuery = sq
	}

	offset := 0
	if off, ok := request.GetArguments()["offset"].(float64); ok && off > 0 {
		offset = int(off)
	}

	columnsOnly := false
	if co, ok := request.GetArguments()["columns_only"].(bool); ok {
		columnsOnly = co
	}
	compact, err := compactQueryFormat(request.GetArguments())
	if err != nil {
		return newToolResultError(err.Error()), nil
	}

	// Fetch extra rows to support client-side offset. Not for all_rows: the
	// sentinel is already the maximum ADT will honor before it silently
	// truncates (see adt.UnlimitedRows), so adding offset on top of it can
	// push the request back over that threshold and reintroduce the same
	// truncation all_rows exists to avoid. The bounded max_rows path still
	// needs +offset — that's deliberate client-side pagination within an
	// intentionally limited request.
	fetchRows := maxRows
	if offset > 0 && !allRows {
		fetchRows = maxRows + offset
	}
	if columnsOnly {
		fetchRows = 1 // minimal fetch for schema
	}

	contents, err := s.adtClient.GetTableContents(ctx, tableName, fetchRows, sqlQuery)
	if err != nil {
		return newToolResultError(fmt.Sprintf("Failed to get table contents: %v", err)), nil
	}

	// Apply client-side offset
	if offset > 0 && contents != nil {
		if offset >= len(contents.Rows) {
			contents.Rows = nil
		} else {
			contents.Rows = contents.Rows[offset:]
			if len(contents.Rows) > maxRows {
				contents.Rows = contents.Rows[:maxRows]
			}
		}
	}

	// Strip rows for columns_only
	if columnsOnly && contents != nil {
		contents.Rows = nil
	}

	return queryResult(contents, compact)
}

func (s *Server) handleRunQuery(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	sqlQuery, ok := request.GetArguments()["sql_query"].(string)
	if !ok || sqlQuery == "" {
		return newToolResultError("sql_query is required"), nil
	}
	compact, err := compactQueryFormat(request.GetArguments())
	if err != nil {
		return newToolResultError(err.Error()), nil
	}

	requested := 0
	if mr, ok := request.GetArguments()["max_rows"].(float64); ok {
		requested = int(mr)
	}
	allRows, _ := request.GetArguments()["all_rows"].(bool)
	maxRows := adt.ResolveRowLimit(allRows, requested)
	if os.Getenv("VSP_DEBUG") == "true" {
		fmt.Fprintf(os.Stderr, "[DEBUG] RunQuery: requested=%d allRows=%v -> maxRows=%d\n", requested, allRows, maxRows)
	}

	contents, err := s.adtClient.RunQuery(ctx, sqlQuery, maxRows)
	if err != nil {
		return newToolResultError(fmt.Sprintf("Failed to run query: %v", err)), nil
	}

	return queryResult(contents, compact)
}

func compactQueryFormat(args map[string]any) (bool, error) {
	value, present := args["format"]
	if !present {
		return false, nil
	}
	format, _ := value.(string)
	switch format {
	case "json":
		return false, nil
	case "compact":
		return true, nil
	default:
		return false, fmt.Errorf("format must be json or compact")
	}
}

func queryResult(contents *adt.TableContentsResult, compact bool) (*mcp.CallToolResult, error) {
	if !compact {
		result, err := json.MarshalIndent(contents, "", "  ")
		if err != nil {
			return nil, err
		}
		return mcp.NewToolResultText(string(result)), nil
	}

	rows := make([][]any, 0, len(contents.Rows))
	for _, row := range contents.Rows {
		values := make([]any, 0, len(contents.Columns))
		for _, column := range contents.Columns {
			values = append(values, row[column.Name])
		}
		rows = append(rows, values)
	}

	payload := struct {
		Columns []adt.TableColumn
		Rows    [][]any
		Notes   []string `json:",omitempty"`
	}{
		Columns: contents.Columns,
		Rows:    rows,
		Notes:   contents.Notes,
	}
	result, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("formatting compact query result: %w", err)
	}
	return mcp.NewToolResultText(string(result)), nil
}

func (s *Server) handleGetCDSDependencies(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	ddlsName, ok := request.GetArguments()["ddls_name"].(string)
	if !ok || ddlsName == "" {
		return newToolResultError("ddls_name is required"), nil
	}

	opts := adt.CDSDependencyOptions{
		DependencyLevel:  "hierarchy",
		WithAssociations: false,
	}

	if level, ok := request.GetArguments()["dependency_level"].(string); ok && level != "" {
		opts.DependencyLevel = level
	}

	if assoc, ok := request.GetArguments()["with_associations"].(bool); ok {
		opts.WithAssociations = assoc
	}

	if pkg, ok := request.GetArguments()["context_package"].(string); ok && pkg != "" {
		opts.ContextPackage = pkg
	}

	dependencyTree, err := s.adtClient.GetCDSDependencies(ctx, ddlsName, opts)
	if err != nil {
		return newToolResultError(fmt.Sprintf("Failed to get CDS dependencies: %v", err)), nil
	}

	// Add metadata summary
	summary := map[string]interface{}{
		"ddls_name":       ddlsName,
		"dependency_tree": dependencyTree,
		"statistics": map[string]interface{}{
			"total_dependencies":    len(dependencyTree.FlattenDependencies()) - 1, // -1 to exclude root
			"dependency_depth":      dependencyTree.GetDependencyDepth(),
			"by_type":               dependencyTree.CountDependenciesByType(),
			"table_dependencies":    len(dependencyTree.GetTableDependencies()),
			"inactive_dependencies": len(dependencyTree.GetInactiveDependencies()),
			"cycles":                dependencyTree.FindCycles(),
		},
	}

	jsonResult, _ := json.MarshalIndent(summary, "", "  ")
	return mcp.NewToolResultText(string(jsonResult)), nil
}

func (s *Server) handleGetStructure(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	structName, ok := request.GetArguments()["structure_name"].(string)
	if !ok || structName == "" {
		return newToolResultError("structure_name is required"), nil
	}

	source, err := s.adtClient.GetStructure(ctx, structName)
	if err != nil {
		return newToolResultError(fmt.Sprintf("Failed to get structure: %v", err)), nil
	}

	return mcp.NewToolResultText(source), nil
}

func (s *Server) handleGetPackage(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	packageName, ok := request.GetArguments()["package_name"].(string)
	if !ok || packageName == "" {
		return newToolResultError("package_name is required"), nil
	}

	// The inventory: TADIR objects with author and date, subpackages, and
	// the abapGit repository registered for the package, in one call.
	if inventory, _ := request.GetArguments()["inventory"].(bool); inventory {
		inv, err := s.adtClient.PackageInventory(ctx, packageName)
		if err != nil {
			return newToolResultError(fmt.Sprintf("Failed to read package inventory: %v", err)), nil
		}
		return newToolResultJSON(inv), nil
	}

	pkg, err := s.adtClient.GetPackage(ctx, packageName)
	if err != nil {
		return newToolResultError(fmt.Sprintf("Failed to get package: %v", err)), nil
	}

	result, _ := json.MarshalIndent(pkg, "", "  ")
	return mcp.NewToolResultText(string(result)), nil
}

func (s *Server) handleGetMessages(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	msgClass, ok := request.GetArguments()["message_class"].(string)
	if !ok || msgClass == "" {
		return newToolResultError("message_class is required"), nil
	}

	mc, err := s.adtClient.GetMessageClass(ctx, msgClass)
	if err != nil {
		return newToolResultError(fmt.Sprintf("Failed to get message class: %v", err)), nil
	}

	result, _ := json.MarshalIndent(mc, "", "  ")
	return mcp.NewToolResultText(string(result)), nil
}

func (s *Server) handleGetTransaction(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	tcode, ok := request.GetArguments()["transaction_name"].(string)
	if !ok || tcode == "" {
		return newToolResultError("transaction_name is required"), nil
	}

	tran, err := s.adtClient.GetTransaction(ctx, tcode)
	if err != nil {
		return newToolResultError(fmt.Sprintf("Failed to get transaction: %v", err)), nil
	}

	result, _ := json.MarshalIndent(tran, "", "  ")
	return mcp.NewToolResultText(string(result)), nil
}

func (s *Server) handleGetTypeInfo(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	typeName, ok := request.GetArguments()["type_name"].(string)
	if !ok || typeName == "" {
		return newToolResultError("type_name is required"), nil
	}

	typeInfo, err := s.adtClient.GetTypeInfo(ctx, typeName)
	if err != nil {
		return newToolResultError(fmt.Sprintf("Failed to get type info: %v", err)), nil
	}

	result, _ := json.MarshalIndent(typeInfo, "", "  ")
	return mcp.NewToolResultText(string(result)), nil
}

func (s *Server) handleGetAPIReleaseState(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	objectURI, ok := request.GetArguments()["object_uri"].(string)
	if !ok || objectURI == "" {
		return newToolResultError("object_uri is required"), nil
	}

	state, err := s.adtClient.GetAPIReleaseState(ctx, objectURI)
	if err != nil {
		return newToolResultError(fmt.Sprintf("Failed to get API release state: %v", err)), nil
	}

	result, _ := json.MarshalIndent(state, "", "  ")
	return mcp.NewToolResultText(string(result)), nil
}
