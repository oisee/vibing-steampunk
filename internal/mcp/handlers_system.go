// Package mcp provides the MCP server implementation for ABAP ADT tools.
// handlers_system.go contains handlers for system information operations.
package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/oisee/vibing-steampunk/pkg/adt"
)

// routeSystemAction routes "system" info/components/connection/features.
func (s *Server) routeSystemAction(ctx context.Context, action, objectType, objectName string, params map[string]any) (*mcp.CallToolResult, bool, error) {
	if action != "system" {
		return nil, false, nil
	}
	switch objectType {
	case "INFO":
		return s.callHandler(ctx, s.handleGetSystemInfo, params)
	case "COMPONENTS":
		return s.callHandler(ctx, s.handleGetInstalledComponents, params)
	case "CONNECTION":
		return s.callHandler(ctx, s.handleGetConnectionInfo, params)
	case "FEATURES":
		return s.callHandler(ctx, s.handleGetFeatures, params)
	}

	// Params form: SAP(action="system", params={"type": "system_info"}).
	// Every other "system" operation (transports, git, install, file I/O) is
	// selected by params.type, so the info operations answer to it too.
	switch getStringParam(params, "type") {
	case "system_info", "info":
		return s.callHandler(ctx, s.handleGetSystemInfo, params)
	case "components", "installed_components":
		return s.callHandler(ctx, s.handleGetInstalledComponents, params)
	case "connection", "connection_info":
		return s.callHandler(ctx, s.handleGetConnectionInfo, params)
	case "features":
		return s.callHandler(ctx, s.handleGetFeatures, params)
	}
	return nil, false, nil
}

// --- System Information Handlers ---

func (s *Server) handleGetSystemInfo(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	info, err := s.adtClient.GetSystemInfo(ctx)
	if err != nil {
		return newToolResultError(fmt.Sprintf("Failed to get system info: %v", err)), nil
	}

	result, _ := json.MarshalIndent(info, "", "  ")
	return mcp.NewToolResultText(string(result)), nil
}

func (s *Server) handleGetInstalledComponents(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	components, err := s.adtClient.GetInstalledComponents(ctx)
	if err != nil {
		return newToolResultError(fmt.Sprintf("Failed to get installed components: %v", err)), nil
	}

	result, _ := json.MarshalIndent(components, "", "  ")
	return mcp.NewToolResultText(string(result)), nil
}

func (s *Server) handleGetConnectionInfo(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	// Return current connection info for introspection
	info := map[string]interface{}{
		"user":   s.config.Username,
		"url":    s.config.BaseURL,
		"client": s.config.Client,
		"mode":   s.config.Mode,
	}

	// Add feature summary
	info["features"] = s.featureProber.FeatureSummary(ctx)

	// Add debugger status
	info["debugger_user"] = strings.ToUpper(s.config.Username) // Debugger uses uppercase

	result, _ := json.MarshalIndent(info, "", "  ")
	return mcp.NewToolResultText(string(result)), nil
}

func (s *Server) handleGetFeatures(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	// Probe all features
	results := s.featureProber.ProbeAll(ctx)

	// Format output
	type featureOutput struct {
		Features map[string]*adt.FeatureStatus `json:"features"`
		Summary  string                        `json:"summary"`
	}

	output := featureOutput{
		Features: make(map[string]*adt.FeatureStatus),
		Summary:  s.featureProber.FeatureSummary(ctx),
	}

	for id, status := range results {
		output.Features[string(id)] = status
	}

	result, _ := json.MarshalIndent(output, "", "  ")
	return mcp.NewToolResultText(string(result)), nil
}

func (s *Server) handleGetAbapHelp(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args := request.GetArguments()
	keyword, topic, version := firstParam(args, "keyword"), firstParam(args, "topic"), firstParam(args, "version")
	if topic != "" {
		docs, err := s.adtClient.GetKeywordDocs(ctx, adt.KeywordDocsRequest{Topic: topic, Version: version})
		if err != nil {
			return newToolResultError(err.Error()), nil
		}
		if docs == nil {
			return newToolResultError(fmt.Sprintf("the ABAP keyword documentation has no topic %s", topic)), nil
		}
		return mcp.NewToolResultText(formatKeywordTopic(docs)), nil
	}
	if keyword == "" {
		return newToolResultError("keyword or topic is required"), nil
	}

	helpResult, err := s.adtClient.GetAbapHelp(ctx, keyword)
	if err != nil {
		return newToolResultError(fmt.Sprintf("GetAbapHelp failed: %v", err)), nil
	}

	docs, docsErr := s.keywordHelp(ctx, keyword, version)
	if docsErr != nil {
		// ZADT_VSP answers for systems without the ADT resource.
		if errResult := s.ensureWSConnected(ctx, "GetAbapHelp"); errResult == nil {
			wsHelp, err := s.amdpWSClient.GetAbapDocumentation(ctx, keyword)
			if err == nil && wsHelp.Found && wsHelp.HTML != "" {
				docs, docsErr = wsHelp.HTML, nil
			}
		}
	}

	// Format output for LLM consumption
	var sb strings.Builder
	fmt.Fprintf(&sb, "ABAP Keyword: %s\n\n", helpResult.Keyword)
	fmt.Fprintf(&sb, "Documentation URL:\n  %s\n\n", helpResult.URL)
	fmt.Fprintf(&sb, "Search Query:\n  %s\n", helpResult.SearchQuery)

	if docsErr != nil {
		fmt.Fprintf(&sb, "\n---\nNote: the system's own documentation could not be read (%v). Use the URL above or WebSearch with the provided query.", docsErr)
	} else {
		fmt.Fprintf(&sb, "\n---\nDocumentation from SAP system:\n\n%s", docs)
	}

	return mcp.NewToolResultText(sb.String()), nil
}

// keywordHelp looks a keyword up in the system's documentation: the page of the
// statement itself when the index has one, and the other hits by name.
func (s *Server) keywordHelp(ctx context.Context, keyword, version string) (string, error) {
	hits, err := s.adtClient.GetKeywordDocs(ctx, adt.KeywordDocsRequest{Query: keyword})
	if err != nil {
		return "", err
	}
	if hits == nil {
		return "Nothing found for " + keyword + ".", nil
	}

	var sb strings.Builder
	// SAP names the page of a statement ABAP<STATEMENT>: ABAPSELECT, ABAPOPEN_CURSOR.
	statement := "ABAP" + strings.ToUpper(strings.Join(strings.Fields(keyword), "_"))
	for _, hit := range hits.Topics {
		if hit.Name != statement {
			continue
		}
		page, err := s.adtClient.GetKeywordDocs(ctx, adt.KeywordDocsRequest{Topic: statement, Version: version})
		if err != nil {
			return "", err
		}
		if page != nil {
			sb.WriteString(formatKeywordTopic(page) + "\n\n")
		}
	}
	sb.WriteString("Index hits (open one with \"topic\"):\n")
	for _, hit := range hits.Topics {
		fmt.Fprintf(&sb, "  %s - %s\n", hit.Name, hit.Text)
	}
	return sb.String(), nil
}

func formatKeywordTopic(docs *adt.KeywordDocs) string {
	var names []string
	for _, t := range docs.Topics {
		// Glossary entries only explain a term; the page text already names them.
		if !strings.HasSuffix(t.Name, "_GLOSRY") {
			names = append(names, t.Name)
		}
	}
	if len(names) == 0 {
		return docs.Text
	}
	return docs.Text + "\n\nLinked topics: " + strings.Join(names, ", ")
}
