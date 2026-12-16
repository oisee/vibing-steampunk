// Package mcp provides the MCP server implementation for ABAP ADT tools.
// handlers_traces.go contains handlers for ABAP profiler traces (ATRA).
package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"github.com/oisee/vibing-steampunk/pkg/adt"
)

// traceAnalysisTypes is the routing table as data; see analysisTypes.
func (s *Server) traceAnalysisTypes() map[string]server.ToolHandlerFunc {
	return map[string]server.ToolHandlerFunc{
		"list_traces":         s.handleListTraces,
		"get_trace":           s.handleGetTrace,
		"list_trace_requests": s.handleListTraceRequests,
	}
}

// routeTracesAction routes trace operations in hyperfocused mode:
//   - analyze with trace types (list_traces, get_trace, list_trace_requests)
//   - create with target="TRACE_REQUEST"
//   - delete with target="TRACE_REQUEST" or target="TRACE"
func (s *Server) routeTracesAction(ctx context.Context, action, objectType, objectName string, params map[string]any) (*mcp.CallToolResult, bool, error) {
	switch {
	case action == "analyze":
		handler, known := s.traceAnalysisTypes()[getStringParam(params, "type")]
		if !known {
			return nil, false, nil
		}
		return s.callHandler(ctx, handler, params)
	case action == "create" && objectType == "TRACE_REQUEST":
		return s.callHandler(ctx, s.handleCreateTraceRequest, params)
	case action == "delete" && objectType == "TRACE_REQUEST":
		if objectName != "" && getStringParam(params, "request_id") == "" {
			params = withParam(params, "request_id", objectName)
		}
		return s.callHandler(ctx, s.handleDeleteTraceRequest, params)
	case action == "delete" && objectType == "TRACE":
		if objectName != "" && getStringParam(params, "trace_id") == "" {
			params = withParam(params, "trace_id", objectName)
		}
		return s.callHandler(ctx, s.handleDeleteTrace, params)
	}
	return nil, false, nil
}

func withParam(params map[string]any, key, value string) map[string]any {
	out := make(map[string]any, len(params)+1)
	for k, v := range params {
		out[k] = v
	}
	out[key] = value
	return out
}

// --- ABAP Profiler / Traces Handlers ---

func (s *Server) handleListTraces(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	opts := &adt.TraceQueryOptions{
		MaxResults: 100,
	}

	if user, ok := request.GetArguments()["user"].(string); ok && user != "" {
		opts.User = user
	}
	if procType, ok := request.GetArguments()["process_type"].(string); ok && procType != "" {
		opts.ProcessType = procType
	}
	if objType, ok := request.GetArguments()["object_type"].(string); ok && objType != "" {
		opts.ObjectType = objType
	}
	if max, ok := request.GetArguments()["max_results"].(float64); ok && max > 0 {
		opts.MaxResults = int(max)
	}

	traces, err := s.adtClient.ListTraces(ctx, opts)
	if err != nil {
		return newToolResultError(fmt.Sprintf("Failed to list traces: %v", err)), nil
	}

	result, _ := json.MarshalIndent(traces, "", "  ")
	return mcp.NewToolResultText(string(result)), nil
}

// defaultTraceTop keeps a hit list readable: a long run has tens of
// thousands of positions, and the few that cost the time sort to the top.
const defaultTraceTop = 50

// rawTraceLimit caps raw=true output; a hit list can be 20 MB of XML.
const rawTraceLimit = 256 * 1024

func (s *Server) handleGetTrace(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args := request.GetArguments()
	traceID := getStringParam(args, "trace_id")
	if traceID == "" {
		return newToolResultError("trace_id is required"), nil
	}
	toolType := getStringParam(args, "tool_type")

	if raw, _ := getBoolParam(args, "raw"); raw {
		body, err := s.adtClient.GetTraceRaw(ctx, traceID, toolType)
		if err != nil {
			return newToolResultError(fmt.Sprintf("Failed to get trace: %v", err)), nil
		}
		if len(body) > rawTraceLimit {
			return mcp.NewToolResultText(fmt.Sprintf("%s\n... [truncated: showing %d of %d bytes]", body[:rawTraceLimit], rawTraceLimit, len(body))), nil
		}
		return mcp.NewToolResultText(string(body)), nil
	}

	opts := adt.TraceGetOptions{
		ToolType: toolType,
		SortBy:   getStringParam(args, "sort_by"),
		Top:      defaultTraceTop,
	}
	if top, ok := getFloatParam(args, "top"); ok {
		opts.Top = int(top) // 0 returns every entry
	}

	analysis, err := s.adtClient.GetTraceAnalysis(ctx, traceID, opts)
	if err != nil {
		return newToolResultError(fmt.Sprintf("Failed to get trace: %v", err)), nil
	}

	result, _ := json.MarshalIndent(analysis, "", "  ")
	return mcp.NewToolResultText(string(result)), nil
}

func (s *Server) handleCreateTraceRequest(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args := request.GetArguments()

	desc := getStringParam(args, "description")
	params := adt.DefaultCallTreeTraceParameters(desc)
	if agg, ok := getBoolParam(args, "aggregate"); ok {
		params.Aggregate = agg
	}
	if db, ok := getBoolParam(args, "db_events"); ok {
		params.DBEvents = db
	}
	if rfc, ok := getBoolParam(args, "rfc_tracing"); ok {
		params.RFCTracing = rfc
	}
	if sz, ok := getFloatParam(args, "max_size_mb"); ok && sz > 0 {
		params.MaxSizeMB = clampInt(int(sz), 1, 1000)
	}
	if mins, ok := getFloatParam(args, "max_minutes"); ok && mins > 0 {
		params.MaxMinutes = clampInt(int(mins), 1, 1440)
	}

	opts := adt.TraceRequestOptions{
		Description: desc,
		ObjectType:  getStringParam(args, "object_type"),
		ObjectName:  getStringParam(args, "object_name"),
		ProcessType: getStringParam(args, "process_type"),
		User:        getStringParam(args, "user"),
		Client:      getStringParam(args, "client"),
		Server:      getStringParam(args, "server"),
		Parameters:  &params,
	}
	if runs, ok := getFloatParam(args, "max_runs"); ok && runs > 0 {
		opts.MaxRuns = clampInt(int(runs), 1, 100)
	}
	if expMins, ok := getFloatParam(args, "expires_minutes"); ok && expMins > 0 {
		opts.Expires = time.Now().UTC().Add(time.Duration(clampInt(int(expMins), 1, 10080)) * time.Minute)
	}

	created, err := s.adtClient.CreateTraceRequest(ctx, opts)
	if err != nil {
		return newToolResultError(fmt.Sprintf("Failed to create trace request: %v", err)), nil
	}

	result, _ := json.MarshalIndent(created, "", "  ")
	return mcp.NewToolResultText(string(result)), nil
}

func (s *Server) handleListTraceRequests(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args := request.GetArguments()
	user := getStringParam(args, "user")
	if raw, _ := getBoolParam(args, "raw"); raw {
		body, err := s.adtClient.ListTraceRequestsRaw(ctx, user)
		if err != nil {
			return newToolResultError(fmt.Sprintf("Failed to list trace requests: %v", err)), nil
		}
		if len(body) > rawTraceLimit {
			return mcp.NewToolResultText(fmt.Sprintf("%s\n... [truncated: showing %d of %d bytes]", body[:rawTraceLimit], rawTraceLimit, len(body))), nil
		}
		return mcp.NewToolResultText(string(body)), nil
	}

	reqs, err := s.adtClient.ListTraceRequests(ctx, user)
	if err != nil {
		return newToolResultError(fmt.Sprintf("Failed to list trace requests: %v", err)), nil
	}

	result, _ := json.MarshalIndent(reqs, "", "  ")
	return mcp.NewToolResultText(string(result)), nil
}

func (s *Server) handleDeleteTraceRequest(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	requestID := getStringParam(request.GetArguments(), "request_id")
	if requestID == "" {
		return newToolResultError("request_id is required"), nil
	}
	if err := s.adtClient.DeleteTraceRequest(ctx, requestID); err != nil {
		return newToolResultError(fmt.Sprintf("Failed to delete trace request: %v", err)), nil
	}
	return mcp.NewToolResultText(fmt.Sprintf("Disarmed trace request %s", requestID)), nil
}

func (s *Server) handleDeleteTrace(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	traceID := getStringParam(request.GetArguments(), "trace_id")
	if traceID == "" {
		return newToolResultError("trace_id is required"), nil
	}
	if err := s.adtClient.DeleteTrace(ctx, traceID); err != nil {
		return newToolResultError(fmt.Sprintf("Failed to delete trace: %v", err)), nil
	}
	return mcp.NewToolResultText(fmt.Sprintf("Deleted trace %s", traceID)), nil
}

func clampInt(v, minVal, maxVal int) int {
	if v < minVal {
		return minVal
	}
	if v > maxVal {
		return maxVal
	}
	return v
}
