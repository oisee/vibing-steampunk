// Package mcp provides the MCP server implementation for ABAP ADT tools.
// handlers_atc.go contains handlers for ATC (ABAP Test Cockpit) operations.
package mcp

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/oisee/vibing-steampunk/pkg/adt"
)

// routeATCAction routes "test" with type=atc.
func (s *Server) routeATCAction(ctx context.Context, action, objectType, objectName string, params map[string]any) (*mcp.CallToolResult, bool, error) {
	if action != "test" {
		return nil, false, nil
	}
	analysisType := getStringParam(params, "type")
	if analysisType == "" {
		// Target form: SAP(action="test", target="ATC", params={"object_uri": ...})
		switch objectType {
		case "ATC":
			analysisType = "atc"
		case "ATC_CUSTOMIZING":
			analysisType = "atc_customizing"
		case "ATC_VARIANTS":
			analysisType = "atc_variants"
		}
	}
	switch analysisType {
	case "atc":
		// The handler expects object_url; object_uri is the documented alias.
		return s.callHandler(ctx, s.handleRunATCCheck, paramsWithAlias(params, "object_url", "object_uri"))
	case "atc_customizing":
		return s.callHandler(ctx, s.handleGetATCCustomizing, params)
	case "atc_variants":
		return s.callHandler(ctx, s.handleListATCVariants, params)
	}
	return nil, false, nil
}

// --- ATC Handlers ---

func (s *Server) handleRunATCCheck(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	return s.longCall(ctx, request, "ATC run", s.runATCCheck)
}

// runATCCheck is handleRunATCCheck without the call budget (see longCall).
func (s *Server) runATCCheck(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	objectURL, ok := request.GetArguments()["object_url"].(string)
	if !ok || objectURL == "" {
		return newToolResultError("object_url is required"), nil
	}

	variant := ""
	if v, ok := request.GetArguments()["variant"].(string); ok {
		variant = v
	}

	maxResults := 100
	if mr, ok := request.GetArguments()["max_results"].(float64); ok && mr > 0 {
		maxResults = int(mr)
	}

	result, err := s.adtClient.RunATCCheck(ctx, objectURL, variant, maxResults)
	if err != nil {
		return newToolResultError(fmt.Sprintf("ATC check failed: %v", err)), nil
	}

	// Format output with summary
	type summary struct {
		TotalObjects  int `json:"totalObjects"`
		TotalFindings int `json:"totalFindings"`
		Errors        int `json:"errors"`
		Warnings      int `json:"warnings"`
		Infos         int `json:"infos"`
	}
	type output struct {
		Summary  summary          `json:"summary"`
		Worklist *adt.ATCWorklist `json:"worklist"`
	}

	sum := summary{TotalObjects: len(result.Objects)}
	for _, obj := range result.Objects {
		sum.TotalFindings += len(obj.Findings)
		for _, f := range obj.Findings {
			switch f.Priority {
			case 1:
				sum.Errors++
			case 2:
				sum.Warnings++
			default:
				sum.Infos++
			}
		}
	}

	out := output{Summary: sum, Worklist: result}
	outputJSON, _ := json.MarshalIndent(out, "", "  ")
	return mcp.NewToolResultText(string(outputJSON)), nil
}

func (s *Server) handleGetATCCustomizing(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	result, err := s.adtClient.GetATCCustomizing(ctx)
	if err != nil {
		return newToolResultError(fmt.Sprintf("Failed to get ATC customizing: %v", err)), nil
	}

	output, _ := json.MarshalIndent(result, "", "  ")
	return mcp.NewToolResultText(string(output)), nil
}

func (s *Server) handleListATCVariants(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	variants, err := s.adtClient.ListATCVariants(ctx, getStringParam(request.GetArguments(), "query"))
	if err != nil {
		return newToolResultError(err.Error()), nil
	}
	output, _ := json.MarshalIndent(variants, "", "  ")
	return mcp.NewToolResultText(string(output)), nil
}
