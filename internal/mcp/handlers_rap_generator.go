package mcp

import (
	"context"
	"fmt"

	"github.com/mark3labs/mcp-go/mcp"

	"github.com/oisee/vibing-steampunk/pkg/adt"
)

func rapGeneratorOptions(args map[string]any) (adt.RAPGeneratorOptions, error) {
	opts := adt.RAPGeneratorOptions{
		Generator: getStringParam(args, "generator"),
		Table:     getStringParam(args, "name"),
		Package:   getStringParam(args, "package"),
		Transport: getStringParam(args, "transport"),
	}
	if v, given := args["content"]; given {
		content, ok := v.(map[string]any)
		if !ok {
			return opts, fmt.Errorf("content must be an object with the values to change")
		}
		opts.Content = content
	}
	return opts, nil
}

// handleReadRAPGenerator answers one reading step of SAP's RAP generator.
func (s *Server) handleReadRAPGenerator(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args := request.GetArguments()
	opts, err := rapGeneratorOptions(args)
	if err != nil {
		return newToolResultError(err.Error()), nil
	}
	var result any
	switch part := getStringParam(args, "part"); part {
	case "", "content":
		result, err = s.adtClient.RAPGeneratorContent(ctx, opts)
	case "schema":
		result, err = s.adtClient.RAPGeneratorSchema(ctx, opts)
	case "validation":
		result, err = s.adtClient.RAPGeneratorValidate(ctx, opts)
	case "preview":
		result, err = s.adtClient.RAPGeneratorPreview(ctx, opts)
	default:
		return newToolResultError(fmt.Sprintf("unknown part %q: use content, schema, validation or preview", part)), nil
	}
	if err != nil {
		return wrapErr("RAPGenerator", err), nil
	}
	return newToolResultJSON(result), nil
}

// handleGenerateRAPService runs SAP's RAP generator.
func (s *Server) handleGenerateRAPService(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	opts, err := rapGeneratorOptions(request.GetArguments())
	if err != nil {
		return newToolResultError(err.Error()), nil
	}
	result, err := s.adtClient.GenerateRAPService(ctx, opts)
	if err != nil {
		return wrapErr("GenerateRAPService", err), nil
	}
	return newToolResultJSON(result), nil
}
