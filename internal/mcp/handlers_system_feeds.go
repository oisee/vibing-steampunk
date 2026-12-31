package mcp

import (
	"context"
	"fmt"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/oisee/vibing-steampunk/pkg/adt"
)

func feedLimitFrom(args map[string]any) int {
	if m, ok := getFloatParam(args, "max_results"); ok && m >= 1 {
		return int(m)
	}
	return 50
}

func (s *Server) handleSystemMessages(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	messages, err := s.adtClient.SystemMessages(ctx, feedLimitFrom(request.GetArguments()))
	if err != nil {
		return newToolResultError(fmt.Sprintf("SystemMessages failed: %v", err)), nil
	}
	return newToolResultJSON(messages), nil
}

// handleGatewayErrors lists the errors without their long text, and gives the
// text of the one named by id.
func (s *Server) handleGatewayErrors(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args := request.GetArguments()
	limit := feedLimitFrom(args)
	entries, err := s.adtClient.GatewayErrors(ctx, limit)
	if err != nil {
		return newToolResultError(fmt.Sprintf("GatewayErrors failed: %v", err)), nil
	}
	id := getStringParam(args, "id")
	for i := range entries {
		if id != "" && entries[i].ID == id {
			return newToolResultJSON([]adt.FeedEntry{entries[i]}), nil
		}
		entries[i].Text = ""
	}
	if id != "" {
		return newToolResultError(fmt.Sprintf("no gateway error %q among the last %d; raise max_results", id, limit)), nil
	}
	return newToolResultJSON(entries), nil
}
