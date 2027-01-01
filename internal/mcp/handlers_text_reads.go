package mcp

import (
	"context"

	"github.com/mark3labs/mcp-go/mcp"
)

// handleGetTransformation reads an XSLT program or simple transformation: SAP(action="read", target="XSLT ...").
func (s *Server) handleGetTransformation(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	return textRead(ctx, request, s.adtClient.GetTransformation)
}

// handleGetKTD reads a knowledge transfer document as Markdown: SAP(action="read", target="SKTD ...").
func (s *Server) handleGetKTD(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	return textRead(ctx, request, s.adtClient.GetKTD)
}

// textRead answers with the text that read returns for the name argument.
func textRead(ctx context.Context, request mcp.CallToolRequest, read func(context.Context, string) (string, error)) (*mcp.CallToolResult, error) {
	name := getStringParam(request.GetArguments(), "name")
	if name == "" {
		return newToolResultError("the object's name is required"), nil
	}
	text, err := read(ctx, name)
	if err != nil {
		return newToolResultError(err.Error()), nil
	}
	return mcp.NewToolResultText(text), nil
}
