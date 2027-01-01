package mcp

import (
	"context"
	"encoding/json"

	"github.com/mark3labs/mcp-go/mcp"
)

// handleGetFeatureToggle reads a feature toggle's state: SAP(action="read", target="FEATURE_TOGGLE ...").
func (s *Server) handleGetFeatureToggle(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	name := getStringParam(request.GetArguments(), "name")
	if name == "" {
		return newToolResultError("the feature toggle's name is required"), nil
	}
	toggle, err := s.adtClient.GetFeatureToggle(ctx, name)
	if err != nil {
		return newToolResultError(err.Error()), nil
	}
	output, _ := json.MarshalIndent(toggle, "", "  ")
	return mcp.NewToolResultText(string(output)), nil
}
