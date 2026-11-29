// Package mcp provides the MCP server implementation for ABAP ADT tools.
// handlers_logpoints.go contains handlers for ABAP dynamic logpoints (ADT /dlp resources).
package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/oisee/vibing-steampunk/pkg/adt"
)

// --- Dynamic Logpoint Handlers (ADT REST, SAP package SDLP_ADT) ---
//
// Unlike breakpoints, dynamic logpoints do not need ZADT_VSP: they are plain
// ADT REST resources. They are user-scoped, expire on their own and never
// touch the source code, so no transport is involved.

// routeLogpointAction routes the logpoint targets of the "debug" action.
func (s *Server) routeLogpointAction(ctx context.Context, action, objectType, objectName string, params map[string]any) (*mcp.CallToolResult, bool, error) {
	if action != "debug" {
		return nil, false, nil
	}
	switch objectType {
	case "LIST_LOGPOINTS":
		return s.callHandler(ctx, s.handleListLogpoints, params)
	case "SET_LOGPOINT":
		return s.callHandler(ctx, s.handleSetLogpoint, params)
	case "DELETE_LOGPOINT":
		return s.callHandler(ctx, s.handleDeleteLogpoint, params)
	case "GET_LOGPOINT_LOGS":
		return s.callHandler(ctx, s.handleGetLogpointLogs, params)
	}
	return nil, false, nil
}

// logpointIDFromArgs builds a logpoint key from the tool arguments.
func logpointIDFromArgs(args map[string]any) (adt.LogpointID, error) {
	// A full logpoint URI (from ListLogpoints/SetLogpoint output) wins.
	if uri, ok := args["logpoint_uri"].(string); ok && uri != "" {
		return adt.ParseLogpointURI(uri)
	}

	program, _ := args["program"].(string)
	include, _ := args["include"].(string)
	groupID, _ := args["group_id"].(string)
	lineFloat, _ := args["line"].(float64)

	if program == "" || groupID == "" || lineFloat <= 0 {
		return adt.LogpointID{}, fmt.Errorf("logpoint_uri, or program + line + group_id, is required")
	}
	if include == "" {
		// For plain reports program and include are identical.
		include = program
	}

	return adt.LogpointID{
		Program: strings.ToUpper(program),
		Include: strings.ToUpper(include),
		Line:    int(lineFloat),
		GroupID: groupID,
	}, nil
}

func (s *Server) handleListLogpoints(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args := request.GetArguments()

	opts := &adt.ListLogpointsOptions{}
	opts.SourceURI, _ = args["source_uri"].(string)
	opts.ObjectType, _ = args["object_type"].(string)
	opts.ObjectName, _ = args["object_name"].(string)
	opts.Include, _ = args["include"].(string)
	opts.Parent, _ = args["parent"].(string)
	opts.User, _ = args["user"].(string)
	opts.UsageType, _ = args["usage_type"].(string)
	opts.ForceRTMUpdate, _ = args["force_rtm_update"].(bool)

	logpoints, err := s.adtClient.ListLogpoints(ctx, opts)
	if err != nil {
		return newToolResultError(fmt.Sprintf("ListLogpoints failed: %v", err)), nil
	}

	if len(logpoints) == 0 {
		return mcp.NewToolResultText("No dynamic logpoints found."), nil
	}

	output, _ := json.MarshalIndent(logpoints, "", "  ")
	return mcp.NewToolResultText(fmt.Sprintf("Dynamic logpoints (%d):\n\n%s", len(logpoints), string(output))), nil
}

func (s *Server) handleSetLogpoint(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	// The gate comes before argument checks, so --read-only answers as such.
	if err := s.adtClient.Safety().CheckOperation(adt.OpCreate, "SetLogpoint"); err != nil {
		return newToolResultError(err.Error()), nil
	}
	args := request.GetArguments()

	opts := &adt.CreateLogpointOptions{}
	opts.SourceURI, _ = args["source_uri"].(string)
	opts.ObjectType, _ = args["object_type"].(string)
	opts.ObjectName, _ = args["object_name"].(string)
	opts.Include, _ = args["include"].(string)
	opts.Parent, _ = args["parent"].(string)
	opts.Fields, _ = args["fields"].(string)
	opts.Condition, _ = args["condition"].(string)
	opts.SubKey, _ = args["subkey"].(string)
	opts.Description, _ = args["description"].(string)
	opts.Inactive, _ = args["inactive"].(bool)

	if lineFloat, ok := args["line"].(float64); ok {
		opts.Line = int(lineFloat)
	}
	if daysFloat, ok := args["retention_days"].(float64); ok {
		opts.RetentionTimeInDays = int(daysFloat)
	}
	if hoursFloat, ok := args["active_hours"].(float64); ok && hoursFloat > 0 {
		opts.ActiveUntil = time.Now().UTC().Add(time.Duration(hoursFloat * float64(time.Hour)))
	}
	if users, ok := args["users"].(string); ok && users != "" {
		opts.Users = splitLogpointList(users)
	}
	if servers, ok := args["servers"].(string); ok && servers != "" {
		opts.Servers = splitLogpointList(servers)
	}

	if opts.Fields == "" && opts.Condition == "" {
		return newToolResultError("fields (or at least condition) is required — a logpoint without logged expressions records nothing"), nil
	}

	logpoint, err := s.adtClient.CreateLogpoint(ctx, opts)
	if err != nil {
		return newToolResultError(fmt.Sprintf("SetLogpoint failed: %v", err)), nil
	}

	var sb strings.Builder
	sb.WriteString("Dynamic logpoint created.\n\n")
	fmt.Fprintf(&sb, "Program:  %s\n", logpoint.Program)
	fmt.Fprintf(&sb, "Include:  %s\n", logpoint.Include)
	fmt.Fprintf(&sb, "Line:     %d\n", logpoint.Line)
	fmt.Fprintf(&sb, "Group ID: %s\n", logpoint.GroupID)
	fmt.Fprintf(&sb, "URI:      %s\n", logpoint.URI)
	if logpoint.Fields != "" {
		fmt.Fprintf(&sb, "Fields:   %s\n", logpoint.Fields)
	}
	if logpoint.Condition != "" {
		fmt.Fprintf(&sb, "Condition: %s\n", logpoint.Condition)
	}
	if logpoint.State != "" {
		fmt.Fprintf(&sb, "State:    %s\n", describeLogpointState(logpoint.State))
	}
	if logpoint.ActiveUntil != "" {
		fmt.Fprintf(&sb, "Active until: %s\n", logpoint.ActiveUntil)
	}
	if logpoint.ExpiresAt != "" {
		fmt.Fprintf(&sb, "Expires at:   %s\n", logpoint.ExpiresAt)
	}
	sb.WriteString("\nPass logpoint_uri to GetLogpointLogs to read recorded values, or to DeleteLogpoint to remove it.")

	return mcp.NewToolResultText(sb.String()), nil
}

func (s *Server) handleDeleteLogpoint(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	if err := s.adtClient.Safety().CheckOperation(adt.OpDelete, "DeleteLogpoint"); err != nil {
		return newToolResultError(err.Error()), nil
	}
	args := request.GetArguments()

	id, err := logpointIDFromArgs(args)
	if err != nil {
		return newToolResultError(err.Error()), nil
	}
	onlyData, _ := args["only_data"].(bool)

	if err := s.adtClient.DeleteLogpoint(ctx, id, onlyData); err != nil {
		return newToolResultError(fmt.Sprintf("DeleteLogpoint failed: %v", err)), nil
	}

	if onlyData {
		return mcp.NewToolResultText(fmt.Sprintf("Recorded results of logpoint %s reset; the logpoint itself is kept.", id)), nil
	}
	return mcp.NewToolResultText(fmt.Sprintf("Logpoint %s deleted.", id)), nil
}

func (s *Server) handleGetLogpointLogs(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args := request.GetArguments()

	id, err := logpointIDFromArgs(args)
	if err != nil {
		return newToolResultError(err.Error()), nil
	}

	opts := &adt.LogpointLogsOptions{IncludeFields: true}
	opts.SubKeyFilter, _ = args["subkey_filter"].(string)
	opts.ForCurrentServerOnly, _ = args["current_server_only"].(bool)
	if includeFields, ok := args["include_fields"].(bool); ok {
		opts.IncludeFields = includeFields
	}
	// Collecting is on by default: without the RTM-to-database transfer,
	// recorded hits are simply not readable yet.
	if collect, ok := args["collect"].(bool); ok {
		opts.SkipCollect = !collect
	}
	opts.CollectCurrentServerOnly = opts.ForCurrentServerOnly
	if maxCount, ok := args["max_count"].(float64); ok && maxCount > 0 {
		opts.MaxCount = int(maxCount)
	}
	if maxEntries, ok := args["max_entries"].(float64); ok && maxEntries > 0 {
		opts.MaxEntries = int(maxEntries)
	}
	if opts.MaxEntries == 0 {
		opts.MaxEntries = 10 // keep the output token-lean by default
	}

	logs, err := s.adtClient.GetLogpointLogs(ctx, id, opts)
	if err != nil {
		return newToolResultError(fmt.Sprintf("GetLogpointLogs failed: %v", err)), nil
	}

	if len(logs.Keys) == 0 {
		var sb strings.Builder
		fmt.Fprintf(&sb, "Logpoint %s has not recorded anything yet.\n\n", id)
		sb.WriteString(describeLogpointCollection(logs.Collected, opts.SkipCollect))
		sb.WriteString("\nTwo things keep a logpoint silent:\n")
		sb.WriteString("1. The instrumentation is woven in at the next program LOAD. A program already in the\n")
		sb.WriteString("   program buffer (PXA) never fires, however often it runs — re-activate/regenerate it\n")
		sb.WriteString("   (or wait for natural invalidation) and run it again.\n")
		sb.WriteString("2. Logpoints only record for code executed in a different SAP session — trigger it from\n")
		sb.WriteString("   SAP GUI, an HTTP call, a unit test run or a report run.")
		return mcp.NewToolResultText(sb.String()), nil
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "Logpoint %s — %d recorded log key(s):\n\n", id, len(logs.Keys))
	for i, key := range logs.Keys {
		fmt.Fprintf(&sb, "%d. subkey %q — %d call(s)", i+1, key.Value, key.Calls)
		if key.LastCall != "" {
			fmt.Fprintf(&sb, ", last %s", key.LastCall)
		}
		sb.WriteString("\n")
		if key.GeneratedAt != "" {
			fmt.Fprintf(&sb, "   program version generated at: %s\n", key.GeneratedAt)
		}
		for _, field := range key.Fields {
			fmt.Fprintf(&sb, "   %s\n", formatLogpointField(field))
		}
		if len(key.Fields) == 0 && key.FieldsURI != "" && !opts.IncludeFields {
			fmt.Fprintf(&sb, "   fields: %s\n", key.FieldsURI)
		}
	}
	if opts.MaxEntries > 0 && len(logs.Keys) > opts.MaxEntries {
		fmt.Fprintf(&sb, "\nField values expanded for the first %d key(s); raise max_entries for more.\n", opts.MaxEntries)
	}
	if summary := describeLogpointCollection(logs.Collected, opts.SkipCollect); summary != "" {
		fmt.Fprintf(&sb, "\n%s", summary)
	}

	return mcp.NewToolResultText(sb.String()), nil
}

// formatLogpointField renders one logged field as "NAME = value (TYPE)".
func formatLogpointField(field adt.LogpointLogField) string {
	line := fmt.Sprintf("%s = %s", field.Name, truncateLogpointValue(field.Value))
	if descriptor := describeLogpointFieldType(field); descriptor != "" {
		line += " (" + descriptor + ")"
	}
	if field.Truncated {
		line += " [truncated by the kernel]"
	}
	return line
}

// describeLogpointFieldType names the ABAP type of an elementary value, or the
// component kind for structures, tables and call stacks.
func describeLogpointFieldType(field adt.LogpointLogField) string {
	if field.Type != "" {
		return field.Type
	}
	switch field.Kind {
	case "S":
		return "structure"
	case "T":
		return "table"
	case "C":
		return "call stack"
	default:
		return ""
	}
}

// describeLogpointCollection reports the RTM-to-database transfer that ran
// before reading, so an empty result is not mistaken for "collection failed".
func describeLogpointCollection(summary *adt.LogpointCollectionSummary, skipped bool) string {
	if skipped {
		return "Log transfer was skipped (collect=false), so hits still sitting in the kernel RTM\n" +
			"buffer are not visible. Read again with collect=true to transfer them."
	}
	if summary == nil {
		return ""
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "Transferred %d log record(s) from the RTM buffer to the database", summary.CollectedLogs)
	if len(summary.Success) > 0 {
		fmt.Fprintf(&sb, " (servers: %s)", strings.Join(summary.Success, ", "))
	}
	sb.WriteString(".")
	if len(summary.Unreached) > 0 {
		fmt.Fprintf(&sb, "\nUnreached servers (their hits stay invisible): %s.", strings.Join(summary.Unreached, ", "))
	}
	for _, failure := range summary.Failures {
		fmt.Fprintf(&sb, "\nTransfer failed on %s: %s %s", failure.Server, failure.ReturnCode, failure.ErrorMessage)
	}
	return sb.String()
}

// splitLogpointList splits a comma- or space-separated argument into entries.
func splitLogpointList(value string) []string {
	fields := strings.FieldsFunc(value, func(r rune) bool {
		return r == ',' || r == ' ' || r == ';'
	})
	result := make([]string, 0, len(fields))
	for _, f := range fields {
		if f != "" {
			result = append(result, f)
		}
	}
	return result
}

// describeLogpointState renders the one-character activation state readably.
func describeLogpointState(state string) string {
	switch state {
	case adt.LogpointStateActive:
		return "A (active)"
	case adt.LogpointStateNotYetActivated:
		return "N (not yet activated)"
	case adt.LogpointStateDeactivated:
		return "D (deactivated)"
	case adt.LogpointStateOtherVersionActive:
		return "O (another program version is active)"
	default:
		return state
	}
}

// truncateLogpointValue keeps logged values from flooding the tool output.
const logpointValueLimit = 500

func truncateLogpointValue(value string) string {
	value = strings.TrimSpace(value)
	if len(value) <= logpointValueLimit {
		return value
	}
	return value[:logpointValueLimit] + fmt.Sprintf("... (%d chars truncated)", len(value)-logpointValueLimit)
}
