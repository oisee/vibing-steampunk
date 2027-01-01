package mcp

import (
	"context"
	"github.com/mark3labs/mcp-go/mcp"
)

func (s *Server) handleGetTableSettings(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	settings, err := s.adtClient.GetTableSettings(ctx, getStringParam(req.GetArguments(), "name"))
	if err != nil {
		return wrapErr("GetTableSettings", err), nil
	}
	return newToolResultJSON(settings), nil
}

func (s *Server) handleUpdateTableSettings(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args := req.GetArguments()
	changes, _ := args["settings"].(map[string]any)
	if err := s.adtClient.UpdateTableSettings(ctx, getStringParam(args, "name"), changes, getStringParam(args, "transport")); err != nil {
		return wrapErr("UpdateTableSettings", err), nil
	}
	return mcp.NewToolResultText("Technical settings saved. Activate the table separately."), nil
}
