// handlers_channels.go reads and writes ABAP Messaging Channel (SAMC) and ABAP
// Push Channel (SAPC) applications. Both are one XML document.
package mcp

import (
	"context"
	"fmt"

	"github.com/mark3labs/mcp-go/mcp"
)

func (s *Server) readChannel(ctx context.Context, objectType, name string) (*mcp.CallToolResult, bool, error) {
	if name == "" {
		return newToolResultError(fmt.Sprintf(`read %s needs a name: SAP(action="read", target="%s ZDEMO")`, objectType, objectType)), true, nil
	}
	definition, err := s.adtClient.GetChannelDefinition(ctx, objectType, name)
	if err != nil {
		return newToolResultError(err.Error()), true, nil
	}
	return mcp.NewToolResultText(definition), true, nil
}

func (s *Server) editChannel(ctx context.Context, objectType, name string, params map[string]any) (*mcp.CallToolResult, bool, error) {
	source := getStringParam(params, "source")
	if name == "" || source == "" {
		return newToolResultError(fmt.Sprintf(`edit %s needs a name and source, the whole definition as read %s returns it`, objectType, objectType)), true, nil
	}
	if err := s.adtClient.UpsertChannelDefinition(ctx, objectType, name, getStringParam(params, "description"),
		getStringParam(params, "package"), getStringParam(params, "transport"), source); err != nil {
		return newToolResultError(err.Error()), true, nil
	}
	return mcp.NewToolResultText(fmt.Sprintf("%s %s written and activated", objectType, name)), true, nil
}
