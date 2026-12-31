package mcp

import (
	"context"
	"encoding/json"

	"github.com/mark3labs/mcp-go/mcp"
)

// handleGetLockObject reads a lock object: SAP(action="read", target="ENQU ...").
func (s *Server) handleGetLockObject(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	name := getStringParam(request.GetArguments(), "name")
	if name == "" {
		return newToolResultError("the lock object's name is required"), nil
	}
	obj, err := s.adtClient.GetLockObject(ctx, name)
	if err != nil {
		return newToolResultError(err.Error()), nil
	}
	output, _ := json.MarshalIndent(obj, "", "  ")
	return mcp.NewToolResultText(string(output)), nil
}

// handleGetTableSettings reads a table's technical settings: SAP(action="read", target="TABL_SETTINGS ...").
func (s *Server) handleGetTableSettings(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	table := getStringParam(request.GetArguments(), "table_name")
	if table == "" {
		return newToolResultError("the table's name is required"), nil
	}
	settings, err := s.adtClient.GetTableSettings(ctx, table)
	if err != nil {
		return newToolResultError(err.Error()), nil
	}
	output, _ := json.MarshalIndent(settings, "", "  ")
	return mcp.NewToolResultText(string(output)), nil
}
