// Package mcp provides the MCP server implementation for ABAP ADT tools.
// handlers_revisions.go contains handlers for object version history operations.
package mcp

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/oisee/vibing-steampunk/pkg/adt"
)

// --- Version History (Revision) Handlers ---

func (s *Server) handleGetRevisions(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	objectType, _ := request.GetArguments()["type"].(string)
	name, _ := request.GetArguments()["name"].(string)

	if objectType == "" || name == "" {
		return newToolResultError("type and name are required"), nil
	}

	opts := &adt.GetSourceOptions{}
	if include, ok := request.GetArguments()["include"].(string); ok && include != "" {
		opts.Include = include
	}
	if parent, ok := request.GetArguments()["parent"].(string); ok && parent != "" {
		opts.Parent = parent
	}

	revisions, err := s.adtClient.GetRevisions(ctx, objectType, name, opts)
	if err != nil {
		return newToolResultError(fmt.Sprintf("GetRevisions failed: %v", err)), nil
	}

	output, _ := json.MarshalIndent(revisions, "", "  ")
	return mcp.NewToolResultText(string(output)), nil
}

// readVersion answers SAP(action="read") with a version: the source of that
// entry of the version history, never the active source in its place.
func (s *Server) readVersion(ctx context.Context, objectType, name, version string, params map[string]any) (*mcp.CallToolResult, bool, error) {
	for _, key := range []string{"method", "summary", "include_hash", "if_none_match"} {
		if _, given := params[key]; given {
			return newToolResultError(fmt.Sprintf("version returns the whole old source; it cannot be combined with %s", key)), true, nil
		}
	}
	source, err := s.adtClient.GetVersionSource(ctx, objectType, name, version, &adt.GetSourceOptions{
		Include: getStringParam(params, "include"),
		Parent:  getStringParam(params, "parent"),
	})
	if err != nil {
		return newToolResultError(err.Error()), true, nil
	}
	return mcp.NewToolResultText(source), true, nil
}

func (s *Server) handleGetRevisionSource(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	versionURI, ok := request.GetArguments()["version_uri"].(string)
	if !ok || versionURI == "" {
		return newToolResultError("version_uri is required (from GetRevisions output)"), nil
	}

	source, err := s.adtClient.GetRevisionSource(ctx, versionURI)
	if err != nil {
		return newToolResultError(fmt.Sprintf("GetRevisionSource failed: %v", err)), nil
	}

	return mcp.NewToolResultText(source), nil
}

func (s *Server) handleCompareVersions(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	objectType, _ := request.GetArguments()["type"].(string)
	name, _ := request.GetArguments()["name"].(string)
	version1, _ := request.GetArguments()["version1_uri"].(string)
	version2, _ := request.GetArguments()["version2_uri"].(string)

	if objectType == "" || name == "" || version1 == "" {
		return newToolResultError("type, name, and version1_uri are required"), nil
	}
	if version2 == "" {
		version2 = "current"
	}

	opts := &adt.GetSourceOptions{}
	if include, ok := request.GetArguments()["include"].(string); ok && include != "" {
		opts.Include = include
	}
	if parent, ok := request.GetArguments()["parent"].(string); ok && parent != "" {
		opts.Parent = parent
	}

	diff, err := s.adtClient.CompareVersions(ctx, objectType, name, version1, version2, opts)
	if err != nil {
		return newToolResultError(fmt.Sprintf("CompareVersions failed: %v", err)), nil
	}

	output, _ := json.MarshalIndent(diff, "", "  ")
	return mcp.NewToolResultText(string(output)), nil
}
