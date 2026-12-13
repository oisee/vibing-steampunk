// Package mcp provides the MCP server implementation for ABAP ADT tools.
// handlers_fileio.go contains handlers for file-based deployment operations.
package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/oisee/vibing-steampunk/pkg/adt"
)

// routeFileIOAction routes file I/O operations.
func (s *Server) routeFileIOAction(ctx context.Context, action, objectType, objectName string, params map[string]any) (*mcp.CallToolResult, bool, error) {
	if action == "system" || action == "edit" {
		fileType := getStringParam(params, "type")
		switch fileType {
		case "deploy_from_file":
			return s.callHandler(ctx, s.handleDeployFromFile, params)
		case "save_to_file":
			return s.callHandler(ctx, s.handleSaveToFile, params)
		case "rename":
			return s.callHandler(ctx, s.handleRenameObject, params)
		}
	}
	return nil, false, nil
}

// --- File-Based Deployment Handlers ---

// Note: CreateFromFile and UpdateFromFile handlers removed - use DeployFromFile instead

func (s *Server) handleDeployFromFile(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	return s.longCall(ctx, request, "deploy_from_file", s.deployFromFile)
}

// deployFromFile is handleDeployFromFile without the call budget (see longCall).
func (s *Server) deployFromFile(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	filePath, ok := request.GetArguments()["file_path"].(string)
	if !ok || filePath == "" {
		return newToolResultError("file_path is required"), nil
	}

	packageName, ok := request.GetArguments()["package_name"].(string)
	if !ok || packageName == "" {
		return newToolResultError("package_name is required"), nil
	}

	transport := ""
	if t, ok := request.GetArguments()["transport"].(string); ok {
		transport = t
	}
	expectedSourceHash, _ := request.GetArguments()["expected_source_hash"].(string)
	result, err := s.adtClient.DeployFromFileWithOptions(ctx, filePath, packageName, transport, &adt.DeployFromFileOptions{
		ExpectedSourceHash: expectedSourceHash,
		Description:        getStringParam(request.GetArguments(), "description"),
	})
	if err != nil {
		return newToolResultError(fmt.Sprintf("DeployFromFile failed: %v", err)), nil
	}

	output, _ := json.MarshalIndent(result, "", "  ")
	res := mcp.NewToolResultText(string(output))
	// The title follows a written object only: on success, or when the source
	// landed and activation alone failed. A refusal (drift, syntax, lock,
	// transport) wrote nothing and must change nothing else either.
	if result != nil && (result.Success || result.ActivationFailed) {
		res = s.withDescription(ctx, res, result.ObjectType, result.ObjectName, getStringParam(request.GetArguments(), "parent"), getStringParam(request.GetArguments(), "description"), transport)
	}
	if result != nil && result.Success && strings.HasPrefix(strings.ToUpper(result.ObjectType), "PROG") {
		src, _ := os.ReadFile(filePath)
		res = withHint(res, s.textPoolHint(ctx, adt.TextPoolTarget{Type: "PROG", Name: result.ObjectName}, string(src)))
	}
	return res, nil
}

func (s *Server) handleSaveToFile(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	// Support both old (objType/objectName/outputPath) and new (object_type/object_name/output_dir) parameter names
	objTypeStr, ok := request.GetArguments()["objType"].(string)
	if !ok || objTypeStr == "" {
		objTypeStr, ok = request.GetArguments()["object_type"].(string)
		if !ok || objTypeStr == "" {
			return newToolResultError("object_type is required (e.g., PROG, CLAS, INTF, FUGR, FUNC, DDLS, BDEF, SRVD)"), nil
		}
	}

	objectName, ok := request.GetArguments()["objectName"].(string)
	if !ok || objectName == "" {
		objectName, ok = request.GetArguments()["object_name"].(string)
		if !ok || objectName == "" {
			return newToolResultError("object_name is required"), nil
		}
	}

	// Check for include parameter (for class includes)
	includeStr := ""
	if inc, ok := request.GetArguments()["include"].(string); ok {
		includeStr = strings.ToLower(inc)
	}

	// Check for parent/function_group parameter (required for FUNC type)
	parentName := ""
	if p, ok := request.GetArguments()["parent"].(string); ok {
		parentName = p
	} else if p, ok := request.GetArguments()["function_group"].(string); ok {
		parentName = p
	} else if p, ok := request.GetArguments()["parentName"].(string); ok {
		parentName = p
	}

	// Parse object type - support both short (PROG) and full (PROG/P) format
	var objType adt.CreatableObjectType
	switch strings.ToUpper(objTypeStr) {
	case "PROG", "PROG/P":
		objType = adt.ObjectTypeProgram
	case "CLAS", "CLAS/OC":
		objType = adt.ObjectTypeClass
	case "INTF", "INTF/OI":
		objType = adt.ObjectTypeInterface
	case "FUGR", "FUGR/F":
		objType = adt.ObjectTypeFunctionGroup
	case "FUNC", "FUGR/FF":
		objType = adt.ObjectTypeFunctionMod
	case "INCL", "PROG/I":
		objType = adt.ObjectTypeInclude
	// RAP types
	case "DDLS", "DDLS/DF":
		objType = adt.ObjectTypeDDLS
	case "BDEF", "BDEF/BDO":
		objType = adt.ObjectTypeBDEF
	case "SRVD", "SRVD/SRV":
		objType = adt.ObjectTypeSRVD
	default:
		objType = adt.CreatableObjectType(objTypeStr)
	}

	outputPath, err := exportOutputPath(request.GetArguments(), objType, objectName, parentName)
	if err != nil {
		return newToolResultError(err.Error()), nil
	}

	// Handle class includes
	if objType == adt.ObjectTypeClass && includeStr != "" && includeStr != "main" {
		var includeType adt.ClassIncludeType
		switch includeStr {
		case "testclasses":
			includeType = adt.ClassIncludeTestClasses
		case "definitions":
			includeType = adt.ClassIncludeDefinitions
		case "implementations":
			includeType = adt.ClassIncludeImplementations
		case "macros":
			includeType = adt.ClassIncludeMacros
		default:
			return newToolResultError(fmt.Sprintf("invalid include type: %s (expected: main, testclasses, definitions, implementations, macros)", includeStr)), nil
		}

		result, err := s.adtClient.SaveClassIncludeToFile(ctx, objectName, includeType, outputPath)
		if err != nil {
			return newToolResultError(fmt.Sprintf("SaveClassIncludeToFile failed: %v", err)), nil
		}
		output, _ := json.MarshalIndent(result, "", "  ")
		return mcp.NewToolResultText(string(output)), nil
	}

	result, err := s.adtClient.SaveToFile(ctx, objType, objectName, parentName, outputPath)
	if err != nil {
		return newToolResultError(fmt.Sprintf("SaveToFile failed: %v", err)), nil
	}

	output, _ := json.MarshalIndent(result, "", "  ")
	return mcp.NewToolResultText(string(output)), nil
}

func (s *Server) handleRenameObject(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	objTypeStr, ok := request.GetArguments()["objType"].(string)
	if !ok || objTypeStr == "" {
		return newToolResultError("objType is required (e.g., CLAS/OC, PROG/P, INTF/OI, FUGR/F)"), nil
	}

	oldName, ok := request.GetArguments()["oldName"].(string)
	if !ok || oldName == "" {
		return newToolResultError("oldName is required"), nil
	}

	newName, ok := request.GetArguments()["newName"].(string)
	if !ok || newName == "" {
		return newToolResultError("newName is required"), nil
	}

	packageName, ok := request.GetArguments()["packageName"].(string)
	if !ok || packageName == "" {
		return newToolResultError("packageName is required"), nil
	}

	transport := ""
	if t, ok := request.GetArguments()["transport"].(string); ok {
		transport = t
	}
	// Parse object type
	objType := adt.CreatableObjectType(objTypeStr)

	result, err := s.adtClient.RenameObject(ctx, objType, oldName, newName, packageName, transport)
	if err != nil {
		return newToolResultError(fmt.Sprintf("RenameObject failed: %v", err)), nil
	}

	output, _ := json.MarshalIndent(result, "", "  ")
	return mcp.NewToolResultText(string(output)), nil
}

// handleEditSource is a long call for the same reason as WriteSource: it
// writes and activates.
func (s *Server) handleEditSource(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	return s.longCall(ctx, request, "EditSource", s.editSource)
}

// editSource is handleEditSource without the call budget (see longCall).
func (s *Server) editSource(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	objectURL, ok := request.GetArguments()["object_url"].(string)
	if !ok || objectURL == "" {
		return newToolResultError("object_url is required"), nil
	}

	oldString, ok := request.GetArguments()["old_string"].(string)
	if !ok || oldString == "" {
		return newToolResultError("old_string is required"), nil
	}

	newString, ok := request.GetArguments()["new_string"].(string)
	if !ok {
		return newToolResultError("new_string is required"), nil
	}

	replaceAll := false
	if r, ok := request.GetArguments()["replace_all"].(bool); ok {
		replaceAll = r
	}

	syntaxCheck := true
	if sc, ok := request.GetArguments()["syntax_check"].(bool); ok {
		syntaxCheck = sc
	}

	caseInsensitive := false
	if ci, ok := request.GetArguments()["case_insensitive"].(bool); ok {
		caseInsensitive = ci
	}

	method := ""
	if m, ok := request.GetArguments()["method"].(string); ok {
		method = m
	}

	// Accepted and ignored. Warnings no longer block an edit (#131), so this
	// has no effect — it is still read so an existing caller that passes it is
	// not rejected for sending an argument that used to be required.
	ignoreWarnings := false
	if iw, ok := request.GetArguments()["ignore_warnings"].(bool); ok {
		ignoreWarnings = iw
	}

	transport := ""
	if t, ok := request.GetArguments()["transport"].(string); ok {
		transport = t
	}
	expectedSourceHash, _ := request.GetArguments()["expected_source_hash"].(string)

	opts := &adt.EditSourceOptions{
		ReplaceAll:         replaceAll,
		SyntaxCheck:        syntaxCheck,
		IgnoreWarnings:     ignoreWarnings,
		CaseInsensitive:    caseInsensitive,
		Method:             method,
		Transport:          transport,
		ExpectedSourceHash: expectedSourceHash,
	}

	result, err := s.adtClient.EditSourceWithOptions(ctx, objectURL, oldString, newString, opts)
	if err != nil {
		return newToolResultError(fmt.Sprintf("EditSource failed: %v", err)), nil
	}

	output, _ := json.MarshalIndent(result, "", "  ")
	return mcp.NewToolResultText(string(output)), nil
}

// exportOutputPath picks where ExportToFile writes: outputPath or output_dir
// as before, else file_path — the name ImportFromFile uses — when it names an
// export file for the object. A file_path that does not is refused with the
// expected name rather than ignored, which used to drop the export into the
// bridge's working directory.
func exportOutputPath(args map[string]any, objType adt.CreatableObjectType, objectName, parentName string) (string, error) {
	if p, ok := args["outputPath"].(string); ok {
		return p, nil
	}
	if p, ok := args["output_dir"].(string); ok {
		return p, nil
	}
	p, ok := args["file_path"].(string)
	if !ok || p == "" {
		return "", nil
	}
	want, err := adt.ExportFilePath(objType, objectName, parentName, p)
	if err != nil {
		return "", err
	}
	if want != p {
		return "", fmt.Errorf("file_path %s is not an export file name for %s; use a name like %s, or pass output_dir", p, objectName, filepath.Base(want))
	}
	return p, nil
}
