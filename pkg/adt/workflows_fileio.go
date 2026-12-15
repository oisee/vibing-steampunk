package adt

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// --- Utility Workflows ---

// RenameObjectResult contains the result of renaming an object.
type RenameObjectResult struct {
	OldName    string   `json:"oldName"`
	NewName    string   `json:"newName"`
	ObjectType string   `json:"objectType"`
	Success    bool     `json:"success"`
	Message    string   `json:"message,omitempty"`
	Errors     []string `json:"errors,omitempty"`
}

// RenameObject renames an ABAP object by creating a copy with the new name and deleting the old one.
//
// Workflow: GetSource → CreateNew → ActivateNew → DeleteOld
//
// This is a destructive operation - use with caution!
func (c *Client) RenameObject(ctx context.Context, objType CreatableObjectType, oldName, newName, packageName, transport string) (*RenameObjectResult, error) {
	result := &RenameObjectResult{
		OldName:    oldName,
		NewName:    newName,
		ObjectType: string(objType),
	}
	var recovered bool
	defer func() {
		if recovered {
			result.Message += " — " + sourceReadBackWarning
		}
	}()

	// A function module is addressable only under its group, and unlike a
	// deploy there is no filename to read it from — the caller passes a bare
	// module name. It does not have to be asked for either: TFDIR maps the
	// module to its group, which is what ResolveFunctionGroup reads. Without
	// this both URLs below came back as "function module requires parent
	// function group name", about a group nobody was ever going to type.
	parentName := ""
	if objType == ObjectTypeFunctionMod {
		group, gerr := c.ResolveFunctionGroup(ctx, oldName)
		if gerr != nil {
			return nil, fmt.Errorf("resolving the function group of %s: %w", oldName, gerr)
		}
		parentName = group
	}

	oldURL, err := c.buildObjectURLWithParent(objType, oldName, parentName)
	if err != nil {
		return nil, err
	}

	// Unified mutation policy gate for the old object being deleted. The mark
	// on the returned context covers exactly the object this gate resolved, so
	// the DeleteObject at the end does not resolve it again while holding the
	// lock it is about to use (issue #91).
	ctx, err = c.gateAndMark(ctx, MutationContext{
		Op:        OpDelete,
		OpName:    "RenameObject",
		ObjectURL: oldURL,
		Transport: transport,
	})
	if err != nil {
		return nil, err
	}

	// If a target package is supplied, gate the create side as well.
	if packageName != "" {
		if err := c.checkMutation(ctx, MutationContext{
			Op:        OpCreate,
			OpName:    "RenameObject",
			Package:   packageName,
			Transport: transport,
		}); err != nil {
			return nil, err
		}
	}

	// 1. Get old object source
	resp, err := c.transport.Request(ctx, oldURL+"/source/main", &RequestOptions{
		Method: "GET",
		Accept: "text/plain",
	})
	if err != nil {
		result.Errors = append(result.Errors, fmt.Sprintf("Failed to read old object: %v", err))
		return result, nil
	}
	oldSource := string(resp.Body)

	// 2. Replace old name with new name in source
	newSource := strings.ReplaceAll(oldSource, strings.ToUpper(oldName), strings.ToUpper(newName))
	newSource = strings.ReplaceAll(newSource, strings.ToLower(oldName), strings.ToLower(newName))

	// 3. Create new object
	err = c.CreateObject(ctx, CreateObjectOptions{
		ObjectType:  objType,
		Name:        newName,
		Description: fmt.Sprintf("Renamed from %s", oldName),
		PackageName: packageName,
		Transport:   transport,
	})
	if err != nil {
		result.Errors = append(result.Errors, fmt.Sprintf("Failed to create new object: %v", err))
		return result, nil
	}

	// 4. Write source to new object. Renaming a module does not move it between
	// groups, so the group resolved above is the new object's too.
	newURL, urlErr := c.buildObjectURLWithParent(objType, newName, parentName)
	if urlErr != nil {
		result.Errors = append(result.Errors, fmt.Sprintf("Failed to address the new object: %v", urlErr))
		return result, nil
	}
	// The new object was created in packageName, which the create-side gate
	// above accepted (and CreateObject checked again). Only mark when a
	// package was actually supplied and therefore actually checked: with
	// packageName empty there is no approved package to stand behind, and
	// leaving the mark off makes UpdateSource fall back to the full gate.
	if packageName != "" {
		ctx = withMutationPackageChecked(ctx, newURL)
	}

	lockResult, err := c.LockObject(ctx, newURL, "MODIFY", transport)
	if err != nil {
		result.Errors = append(result.Errors, fmt.Sprintf("Failed to lock new object: %v", err))
		return result, nil
	}

	// Track the release explicitly. The old form was an unconditional defer
	// plus an inline unlock on the happy path, so every successful rename sent
	// a second UNLOCK for a handle that was already gone.
	newUnlocked := false
	defer func() {
		if !newUnlocked {
			if unlockErr := c.releaseLockAfterFailure(ctx, newURL, lockResult.LockHandle); unlockErr != nil {
				result.Errors = append(result.Errors, strandedLockAdvice(newURL, unlockErr))
			}
		}
	}()

	err = c.updateSourceAndRecord(ctx, newURL+"/source/main", newSource, lockResult.LockHandle, transport, &recovered)
	if err != nil {
		result.Errors = append(result.Errors, fmt.Sprintf("Failed to write source: %v", err))
		return result, nil
	}

	newUnlocked = true
	if unlockErr := c.UnlockObject(ctx, newURL, lockResult.LockHandle); unlockErr != nil {
		result.Errors = append(result.Errors, strandedLockAdvice(newURL, unlockErr))
	}

	// 5. Activate new object
	activation, err := c.Activate(ctx, newURL, newName)
	if err != nil {
		result.Errors = append(result.Errors, fmt.Sprintf("Failed to activate new object: %v", err))
		return result, nil
	}
	// Step 6 deletes the original, and it must not run on the strength of an
	// activation nobody read. A refusal arrives inside a 200 with the reason in
	// the body, so looking only at err would delete the object that worked and
	// keep the copy that does not compile. The copy is left behind, inactive,
	// for whoever comes to fix it.
	if !activation.Success {
		result.Errors = append(result.Errors, activation.ProblemLines()...)
		result.Message = fmt.Sprintf("%s was created but would not activate, so %s has been left exactly where it was", newName, oldName)
		return result, nil
	}

	// 6. Delete old object
	oldLockResult, err := c.LockObject(ctx, oldURL, "MODIFY", transport)
	if err != nil {
		result.Message = fmt.Sprintf("New object %s created successfully, but failed to lock old object %s for deletion: %v. Please delete manually.", newName, oldName, err)
		result.Success = true
		return result, nil
	}

	// A successful DELETE consumes the lock with the object; anything else
	// leaves the ENQUEUE on an object the user has just been told to delete by
	// hand — which is precisely what would make the manual delete fail. This
	// branch had no defer at all, so the failure path returned Success=true
	// with the lock still held and nothing said about it.
	oldReleased := false
	defer func() {
		if !oldReleased {
			if unlockErr := c.releaseLockAfterFailure(ctx, oldURL, oldLockResult.LockHandle); unlockErr != nil {
				result.Errors = append(result.Errors, strandedLockAdvice(oldURL, unlockErr))
			}
		}
	}()

	err = c.DeleteObject(ctx, oldURL, oldLockResult.LockHandle, transport)
	if err != nil {
		result.Message = fmt.Sprintf("New object %s created successfully, but failed to delete old object %s: %v. Please delete manually.", newName, oldName, err)
		result.Success = true
		return result, nil
	}
	oldReleased = true

	result.Success = true
	result.Message = fmt.Sprintf("Successfully renamed %s to %s", oldName, newName)
	return result, nil
}

// SaveToFileResult contains the result of saving an object to a file.
type SaveToFileResult struct {
	ObjectName string `json:"objectName"`
	ObjectType string `json:"objectType"`
	FilePath   string `json:"filePath"`
	LineCount  int    `json:"lineCount"`
	Success    bool   `json:"success"`
	Message    string `json:"message,omitempty"`
}

// exportExtension is the file suffix ExportToFile writes for each type: the
// one ParseABAPFile reads back as the same type.
func exportExtension(objType CreatableObjectType) string {
	switch objType {
	case ObjectTypeClass:
		return ".clas.abap"
	case ObjectTypeProgram:
		return ".prog.abap"
	case ObjectTypeInterface:
		return ".intf.abap"
	case ObjectTypeFunctionGroup:
		return ".fugr.abap"
	case ObjectTypeFunctionMod:
		return ".func.abap"
	case ObjectTypeInclude:
		// Plain .abap made the importer guess, and an include has nothing in
		// it to guess from (issue #235).
		return ".incl.abap"
	// RAP object types (using ABAPGit-compatible extensions)
	case ObjectTypeDDLS:
		return ".ddls.asddls"
	case ObjectTypeBDEF:
		return ".bdef.asbdef"
	case ObjectTypeSRVD:
		return ".srvd.srvdsrv"
	default:
		return ".abap"
	}
}

// ExportFilePath is the path ExportToFile writes an object to. outputPath is
// either a directory or the file itself. It is the file when it already ends
// in the type's suffix (case aside); an include also accepts a bare
// {name}.abap, which is what its suffix used to be, but not a name carrying
// another type's suffix such as zx.prog.abap, which would read back as that
// type.
//
// A function module exported with its group gets abapGit's name,
// {group}.fugr.{module}.abap, which carries the group the module is addressed
// under; without a group it is {module}.func.abap.
func ExportFilePath(objType CreatableObjectType, objectName, parentName, outputPath string) (string, error) {
	if outputPath == "" {
		outputPath = "."
	}
	base := filepath.Base(outputPath)
	lowerBase := strings.ToLower(base)
	switch {
	case strings.HasSuffix(lowerBase, exportExtension(objType)):
		return outputPath, nil
	case objType == ObjectTypeFunctionMod:
		if _, _, ok := fugrMember(base); ok {
			return outputPath, nil
		}
	case objType == ObjectTypeInclude && strings.HasSuffix(lowerBase, ".abap"):
		if strings.Contains(strings.TrimSuffix(lowerBase, ".abap"), ".") {
			return "", fmt.Errorf("cannot export include %s to %s: that name says another type and would read back as it; use {name}.incl.abap", objectName, base)
		}
		return outputPath, nil
	}
	// Replace namespace slashes with # for filesystem compatibility (abapGit convention)
	safe := func(name string) string { return strings.ReplaceAll(strings.ToLower(name), "/", "#") }
	fileName := safe(objectName) + exportExtension(objType)
	if objType == ObjectTypeFunctionMod && parentName != "" {
		fileName = safe(parentName) + ".fugr." + safe(objectName) + ".abap"
	}
	return filepath.Join(outputPath, fileName), nil
}

// SaveToFile saves an ABAP object's source code to a local file.
//
// Workflow: GetSource → WriteFile
//
// The file extension is automatically determined based on object type.
func (c *Client) SaveToFile(ctx context.Context, objType CreatableObjectType, objectName, parentName, outputPath string) (*SaveToFileResult, error) {
	result := &SaveToFileResult{
		ObjectName: objectName,
		ObjectType: string(objType),
	}

	// 1-2. Build the file path; ExportFilePath says how each type is named.
	filePath, err := ExportFilePath(objType, objectName, parentName, outputPath)
	if err != nil {
		return nil, err
	}
	result.FilePath = filePath

	// 3. Get object source
	objectURL, err := c.buildObjectURLWithParent(objType, objectName, parentName)
	if err != nil {
		return nil, err
	}

	resp, err := c.transport.Request(ctx, objectURL+"/source/main", &RequestOptions{
		Method: "GET",
		Accept: "text/plain",
	})
	if err != nil {
		result.Message = fmt.Sprintf("Failed to read object: %v", err)
		return result, nil
	}

	source := string(resp.Body)
	result.LineCount = len(strings.Split(source, "\n"))

	// 4. Write to file
	// Create the directory rather than failing on it. A caller naming an output
	// directory has said where they want the file; refusing because that
	// directory does not exist yet turns a one-line call into two, and the error
	// arrives as a write failure on the object rather than as "make the folder".
	if dir := filepath.Dir(result.FilePath); dir != "" && dir != "." {
		if mkErr := os.MkdirAll(dir, 0755); mkErr != nil {
			return nil, fmt.Errorf("creating output directory %s: %w", dir, mkErr)
		}
	}

	err = os.WriteFile(result.FilePath, []byte(source), 0644)
	if err != nil {
		result.Message = fmt.Sprintf("Failed to write file: %v", err)
		return result, nil
	}

	result.Success = true
	result.Message = fmt.Sprintf("Saved %s %s to %s (%d lines)", objType, objectName, result.FilePath, result.LineCount)
	return result, nil
}

// SaveClassIncludeToFile saves a class include's source code to a local file.
//
// Workflow: GetClassInclude → WriteFile
//
// The file extension is determined by the include type (abapGit-compatible):
//   - testclasses  → .clas.testclasses.abap
//   - definitions  → .clas.locals_def.abap
//   - implementations → .clas.locals_imp.abap
//   - macros       → .clas.macros.abap
//   - main         → .clas.abap
func (c *Client) SaveClassIncludeToFile(ctx context.Context, className string, includeType ClassIncludeType, outputPath string) (*SaveToFileResult, error) {
	result := &SaveToFileResult{
		ObjectName: className,
		ObjectType: fmt.Sprintf("CLAS.%s", includeType),
	}

	// 1. Determine file extension based on include type
	var ext string
	switch includeType {
	case ClassIncludeTestClasses:
		ext = ".clas.testclasses.abap"
	case ClassIncludeDefinitions:
		ext = ".clas.locals_def.abap"
	case ClassIncludeImplementations:
		ext = ".clas.locals_imp.abap"
	case ClassIncludeMacros:
		ext = ".clas.macros.abap"
	case ClassIncludeMain, "":
		ext = ".clas.abap"
	default:
		ext = ".clas.abap"
	}

	// 2. Build file path
	if outputPath == "" {
		outputPath = "."
	}
	if !strings.HasSuffix(outputPath, ext) {
		// outputPath is a directory
		className = strings.ToLower(className)
		// Replace namespace slashes with # for filesystem compatibility (abapGit convention)
		safeFileName := strings.ReplaceAll(className, "/", "#")
		result.FilePath = filepath.Join(outputPath, safeFileName+ext)
	} else {
		result.FilePath = outputPath
	}

	// 3. Get class include source
	source, err := c.GetClassInclude(ctx, className, includeType)
	if err != nil {
		result.Message = fmt.Sprintf("Failed to read class include: %v", err)
		return result, nil
	}

	result.LineCount = len(strings.Split(source, "\n"))

	// 4. Write to file
	// Create the directory rather than failing on it. A caller naming an output
	// directory has said where they want the file; refusing because that
	// directory does not exist yet turns a one-line call into two, and the error
	// arrives as a write failure on the object rather than as "make the folder".
	if dir := filepath.Dir(result.FilePath); dir != "" && dir != "." {
		if mkErr := os.MkdirAll(dir, 0755); mkErr != nil {
			return nil, fmt.Errorf("creating output directory %s: %w", dir, mkErr)
		}
	}

	err = os.WriteFile(result.FilePath, []byte(source), 0644)
	if err != nil {
		result.Message = fmt.Sprintf("Failed to write file: %v", err)
		return result, nil
	}

	result.Success = true
	result.Message = fmt.Sprintf("Saved %s %s.%s to %s (%d lines)", "CLAS", className, includeType, result.FilePath, result.LineCount)
	return result, nil
}
