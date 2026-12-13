// Package mcp provides the MCP server implementation for ABAP ADT tools.
// handlers_deploy.go contains handlers for deploying abapGit-format ZIPs to SAP packages.
package mcp

import (
	"context"
	"fmt"
	"net/url"
	"sort"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/oisee/vibing-steampunk/embedded/deps"
	"github.com/oisee/vibing-steampunk/pkg/adt"
)

// objectTypeMapping maps deployment type strings to CreatableObjectType and URL patterns
var objectTypeMapping = map[string]struct {
	creatableType adt.CreatableObjectType
	urlPattern    string // format string with %s for name
}{
	"PROG": {adt.ObjectTypeProgram, "/sap/bc/adt/programs/programs/%s"},
	"CLAS": {adt.ObjectTypeClass, "/sap/bc/adt/oo/classes/%s"},
	"INTF": {adt.ObjectTypeInterface, "/sap/bc/adt/oo/interfaces/%s"},
	"DDLS": {adt.ObjectTypeDDLS, "/sap/bc/adt/ddic/ddl/sources/%s"},
	"BDEF": {adt.ObjectTypeBDEF, "/sap/bc/adt/bo/behaviordefinitions/%s"},
	"SRVD": {adt.ObjectTypeSRVD, "/sap/bc/adt/ddic/srvd/sources/%s"},
}

// handleDeployZip deploys objects from an embedded abapGit-format ZIP to a SAP package.
// Uses a 3-phase approach for bulk deployment:
//
//	Phase 1: Create all objects (empty shells)
//	Phase 2: Upload source code (Lock → UpdateSource → Unlock, NO syntax check)
//	Phase 3: Mass activate all objects
func (s *Server) handleDeployZip(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	return s.longCall(ctx, request, "deploy_zip", s.deployZip)
}

// deployZip is handleDeployZip without the call budget (see longCall).
func (s *Server) deployZip(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	// Parse parameters
	source, _ := request.GetArguments()["source"].(string)
	if source == "" {
		return newToolResultError("source is required (e.g., 'abapgit-standalone', 'abapgit-full')"), nil
	}

	packageName, _ := request.GetArguments()["package"].(string)
	if packageName == "" {
		return newToolResultError("package is required (e.g., '$ZGIT')"), nil
	}
	packageName = strings.ToUpper(packageName)

	dryRun := false
	if dr, ok := request.GetArguments()["dry_run"].(bool); ok {
		dryRun = dr
	}

	typeFilter := ""
	if tf, ok := request.GetArguments()["type_filter"].(string); ok {
		typeFilter = strings.ToUpper(tf)
	}

	nameFilter := ""
	if nf, ok := request.GetArguments()["name_filter"].(string); ok {
		nameFilter = strings.ToUpper(nf)
	}

	// Get ZIP data
	// An embedded archive can be known and still be empty, because it is baked in
	// at build time; unpacking those zero bytes reports a successful deployment
	// of nothing.
	zipData, derr := deps.RequireDependencyZIP(source)
	if derr != nil {
		return newToolResultError(derr.Error()), nil
	}
	return s.deployZipArchive(ctx, source, packageName, zipData, dryRun, typeFilter, nameFilter)
}

// deployZipArchive is deployZip after the arguments are parsed and the archive
// is loaded.
func (s *Server) deployZipArchive(ctx context.Context, source, packageName string, zipData []byte, dryRun bool, typeFilter, nameFilter string) (*mcp.CallToolResult, error) {
	var sb strings.Builder
	fmt.Fprintf(&sb, "DeployZip: %s → %s\n", source, packageName)
	sb.WriteString(strings.Repeat("=", 60) + "\n\n")
	fmt.Fprintf(&sb, "Source: %s (%d bytes)\n", source, len(zipData))
	fmt.Fprintf(&sb, "Target: %s\n\n", packageName)

	// Parse ZIP
	files, err := deps.UnzipInMemory(zipData)
	if err != nil {
		return newToolResultError(fmt.Sprintf("Failed to parse ZIP: %v", err)), nil
	}

	// Create deployment plan
	plan := deps.CreateDeploymentPlan(source, packageName, files)
	fmt.Fprintf(&sb, "Found %d objects in %d files\n\n", plan.TotalObjects, plan.TotalFiles)

	// Filter and classify objects
	var deployable, skipped []deps.DeploymentObject
	for _, obj := range plan.Objects {
		// Type filter
		if typeFilter != "" && obj.Type != typeFilter {
			continue
		}
		// Name filter (simple wildcard)
		if nameFilter != "" {
			pattern := strings.ReplaceAll(nameFilter, "*", "")
			if !strings.Contains(obj.Name, pattern) {
				continue
			}
		}

		if _, ok := objectTypeMapping[obj.Type]; ok {
			deployable = append(deployable, obj)
		} else {
			skipped = append(skipped, obj)
		}
	}

	// Show deployment plan
	fmt.Fprintf(&sb, "Deployment Plan (%d deployable, %d skipped):\n", len(deployable), len(skipped))
	sb.WriteString(strings.Repeat("-", 60) + "\n")

	for _, obj := range deployable {
		includeInfo := ""
		if len(obj.Includes) > 0 {
			includeInfo = fmt.Sprintf(" [+%s]", strings.Join(sortedIncludeKeys(obj.Includes), ","))
		}
		fmt.Fprintf(&sb, "  ✓ %-6s %-40s%s\n", obj.Type, obj.Name, includeInfo)
	}

	if len(skipped) > 0 {
		sb.WriteString("\n  Skipped (requires ZADT_VSP):\n")
		for _, obj := range skipped {
			fmt.Fprintf(&sb, "  ⊘ %-6s %s\n", obj.Type, obj.Name)
		}
	}

	sb.WriteString(strings.Repeat("-", 60) + "\n\n")

	if dryRun {
		sb.WriteString("Dry run - no changes made.\n")
		return mcp.NewToolResultText(sb.String()), nil
	}

	// Everything above is local: the ZIP and the plan. From here on objects are
	// created, written and activated, so a read-only server stops here, before
	// the first request, rather than reporting one refusal per object.
	if gateErr := s.adtClient.Safety().CheckOperation(adt.OpCreate, "DeployZip"); gateErr != nil {
		return newToolResultError(gateErr.Error() + " (dry_run=true shows the plan)"), nil
	}

	if len(deployable) == 0 {
		sb.WriteString("Nothing to deploy.\n")
		return mcp.NewToolResultText(sb.String()), nil
	}

	// Ensure package exists
	fmt.Fprintf(&sb, "Checking package %s...\n", packageName)
	pkg, pkgErr := s.adtClient.GetPackage(ctx, packageName)
	if pkgErr != nil || pkg.URI == "" {
		fmt.Fprintf(&sb, "Creating package %s...\n", packageName)
		err = s.adtClient.CreateObject(ctx, adt.CreateObjectOptions{
			ObjectType:  adt.ObjectTypePackage,
			Name:        packageName,
			Description: fmt.Sprintf("Deployed from %s", source),
		})
		if err != nil {
			// Tolerate "already exists" - GetPackage may fail for $ packages
			if strings.Contains(err.Error(), "AlreadyExists") || strings.Contains(err.Error(), "already exist") {
				fmt.Fprintf(&sb, "  ✓ Package already exists\n")
			} else {
				return newToolResultError(fmt.Sprintf("Failed to create package: %v", err)), nil
			}
		} else {
			fmt.Fprintf(&sb, "  ✓ Package created\n")
		}
	} else {
		fmt.Fprintf(&sb, "  ✓ Package exists\n")
	}
	sb.WriteString("\n")

	// ================================================================
	// PHASE 1: Create all objects (empty shells)
	// ================================================================
	sb.WriteString("Phase 1: Creating objects...\n")
	var createSuccess, createSkipped, createFailed int

	for i, obj := range deployable {
		typeInfo, ok := objectTypeMapping[obj.Type]
		if !ok {
			continue
		}

		desc := obj.Description
		if desc == "" {
			desc = obj.Name
		}

		fmt.Fprintf(&sb, "  [%d/%d] Create %s %s... ", i+1, len(deployable), obj.Type, obj.Name)

		err := s.adtClient.CreateObject(ctx, adt.CreateObjectOptions{
			ObjectType:  typeInfo.creatableType,
			Name:        obj.Name,
			Description: desc,
			PackageName: packageName,
		})
		if err != nil {
			if strings.Contains(err.Error(), "AlreadyExists") || strings.Contains(err.Error(), "already exist") {
				fmt.Fprintf(&sb, "exists\n")
				createSkipped++
			} else {
				fmt.Fprintf(&sb, "FAIL: %v\n", err)
				createFailed++
			}
		} else {
			fmt.Fprintf(&sb, "ok\n")
			createSuccess++
		}
	}

	fmt.Fprintf(&sb, "\n  Phase 1 summary: %d created, %d existed, %d failed\n\n", createSuccess, createSkipped, createFailed)

	// ================================================================
	// PHASE 2: Upload source (Lock → UpdateSource → Unlock, NO syntax check)
	// ================================================================
	sb.WriteString("Phase 2: Uploading source code...\n")
	var uploadSuccess, uploadFailed int
	var uploadFailures []string

	for i, obj := range deployable {
		typeInfo, ok := objectTypeMapping[obj.Type]
		if !ok {
			continue
		}

		encodedName := url.PathEscape(strings.ToLower(obj.Name))
		objectURL := fmt.Sprintf(typeInfo.urlPattern, encodedName)
		sourceURL := objectURL + "/source/main"

		fmt.Fprintf(&sb, "  [%d/%d] Upload %s %s... ", i+1, len(deployable), obj.Type, obj.Name)

		// Run UpdateSource's own gate here, before the lock. Called from
		// inside the lock window it resolves the object's package over the
		// wire — a stateless request that retires the session the lock handle
		// belongs to, so the upload comes back 423 (issue #91). The returned
		// context carries the result of that check for this object only.
		objCtx, err := s.adtClient.PrepareSourceUpdate(ctx, objectURL, "")
		if err != nil {
			fmt.Fprintf(&sb, "BLOCKED: %v\n", err)
			uploadFailed++
			uploadFailures = append(uploadFailures, fmt.Sprintf("%s %s: %v", obj.Type, obj.Name, err))
			continue
		}

		// Lock
		lockResult, err := s.adtClient.LockObject(objCtx, objectURL, "MODIFY")
		if err != nil {
			fmt.Fprintf(&sb, "LOCK FAIL: %v\n", err)
			uploadFailed++
			uploadFailures = append(uploadFailures, fmt.Sprintf("%s %s: lock failed: %v", obj.Type, obj.Name, err))
			continue
		}

		// An object already captured in a request comes back from the LOCK
		// with that request (CorrNr), and SAP binds the writes to it whether
		// or not they name it. Run it through the transportable-edit policy
		// as the regular write paths do, and pass it on to every write, so
		// the gate inside each write sees the request it is really in.
		transport, err := s.adtClient.ResolveLockTransport("", lockResult.CorrNr, "DeployZip")
		if err != nil {
			unlockErr := s.unlockAfterUpload(objCtx, objectURL, lockResult.LockHandle)
			fmt.Fprintf(&sb, "BLOCKED: %v\n", err)
			uploadFailed++
			uploadFailures = append(uploadFailures, fmt.Sprintf("%s %s: %v", obj.Type, obj.Name, err))
			if unlockErr != nil {
				uploadFailures = append(uploadFailures,
					fmt.Sprintf("%s %s: LEFT LOCKED — unlock also failed: %v (clear it in SM12, or wait for the ADT session timeout)", obj.Type, obj.Name, unlockErr))
			}
			continue
		}

		// Upload source (no syntax check!)
		err = s.adtClient.UpdateSource(objCtx, sourceURL, obj.MainSource, lockResult.LockHandle, transport)
		var written []string
		var includeFailures []string
		if err == nil && obj.Type == "CLAS" && len(obj.Includes) > 0 {
			// The class's other includes go in the same lock window and the
			// same stateful session as the main source: no stateless request
			// between the LOCK and these writes (#91). objCtx carries the
			// class's package check, which covers its includes too.
			written, includeFailures = s.writeClassIncludesLocked(objCtx, obj, lockResult.LockHandle, transport)
		}
		if err != nil {
			// Always try to unlock even if upload fails — on a context of its
			// own: the upload may have failed because objCtx ran out (a call
			// budget), and an UNLOCK on it would fail before it was sent.
			unlockErr := s.unlockAfterUpload(objCtx, objectURL, lockResult.LockHandle)
			fmt.Fprintf(&sb, "UPLOAD FAIL: %v\n", err)
			uploadFailed++
			uploadFailures = append(uploadFailures, fmt.Sprintf("%s %s: upload failed: %v", obj.Type, obj.Name, err))
			if unlockErr != nil {
				uploadFailures = append(uploadFailures,
					fmt.Sprintf("%s %s: LEFT LOCKED — unlock also failed: %v (clear it in SM12, or wait for the ADT session timeout)", obj.Type, obj.Name, unlockErr))
			}
			continue
		}

		// Unlock, also when the call's budget ran out during the upload.
		err = s.unlockAfterUpload(objCtx, objectURL, lockResult.LockHandle)
		if err != nil {
			// Not fatal for the source, which is written — but the object is
			// left locked, so it is fatal for the next person to touch it and
			// must not be swallowed into the summary as a success.
			fmt.Fprintf(&sb, "UNLOCK FAIL: %v\n", err)
			uploadFailures = append(uploadFailures,
				fmt.Sprintf("%s %s: source uploaded but LEFT LOCKED: %v (clear it in SM12, or wait for the ADT session timeout)", obj.Type, obj.Name, err))
		}

		if len(includeFailures) > 0 {
			fmt.Fprintf(&sb, "PARTIAL [written: main%s]\n", joinIncludeList(written))
			uploadFailed++
			for _, f := range includeFailures {
				uploadFailures = append(uploadFailures, fmt.Sprintf("%s %s: %s", obj.Type, obj.Name, f))
			}
			continue
		}
		if obj.Type == "CLAS" && len(obj.Includes) > 0 {
			fmt.Fprintf(&sb, "ok [written: main%s]\n", joinIncludeList(written))
		} else {
			fmt.Fprintf(&sb, "ok\n")
		}
		uploadSuccess++
	}

	fmt.Fprintf(&sb, "\n  Phase 2 summary: %d uploaded, %d failed\n\n", uploadSuccess, uploadFailed)

	// ================================================================
	// PHASE 3: Iterative activation
	// ================================================================
	sb.WriteString("Phase 3: Iterative activation...\n")
	iterResult, err := s.adtClient.ActivatePackageIterative(ctx, packageName, 5)
	if err != nil {
		fmt.Fprintf(&sb, "  Activation error: %v\n", err)
	} else {
		for i, pass := range iterResult.Passes {
			fmt.Fprintf(&sb, "  Pass %d: %d activated, %d failed\n", i+1, len(pass.Activated), len(pass.Failed))
		}
		fmt.Fprintf(&sb, "  Total: %d activated across %d pass(es)\n", iterResult.TotalActivated, iterResult.Iterations)
		if iterResult.StillInactive == 0 {
			sb.WriteString("  All objects active — deployment verified.\n")
		} else {
			fmt.Fprintf(&sb, "  WARNING: %d object(s) still inactive in %s\n", iterResult.StillInactive, packageName)
		}
	}

	// ================================================================
	// SUMMARY
	// ================================================================
	sb.WriteString("\n" + strings.Repeat("=", 60) + "\n")
	fmt.Fprintf(&sb, "Deployment complete:\n")
	fmt.Fprintf(&sb, "  Phase 1 (Create):   %d ok, %d existed, %d failed\n", createSuccess, createSkipped, createFailed)
	fmt.Fprintf(&sb, "  Phase 2 (Upload):   %d ok, %d failed\n", uploadSuccess, uploadFailed)
	if iterResult != nil {
		fmt.Fprintf(&sb, "  Phase 3 (Activate): %s\n", iterResult.Summary)
	}

	if len(uploadFailures) > 0 {
		sb.WriteString("\nUpload failures:\n")
		for _, f := range uploadFailures {
			fmt.Fprintf(&sb, "  • %s\n", f)
		}
	}

	if len(skipped) > 0 {
		fmt.Fprintf(&sb, "\n%d objects skipped (not supported via ADT native).\n", len(skipped))
		sb.WriteString("Install ZADT_VSP to enable full object type support.\n")
	}

	return mcp.NewToolResultText(sb.String()), nil
}

// unlockAfterUpload releases a deploy_zip lock on a context detached from
// ctx's cancellation, with a deadline of its own, so the UNLOCK is sent even
// when the call's budget ran out inside the lock window.
func (s *Server) unlockAfterUpload(ctx context.Context, objectURL, lockHandle string) error {
	unlockCtx, cancel := adt.CleanupContext(ctx)
	defer cancel()
	return s.adtClient.UnlockObject(unlockCtx, objectURL, lockHandle)
}

// abapGitIncludeOrder is the order a class's includes are written in: local
// types before the local implementations and macros that use them, test
// classes last, as abapGit deploys them.
var abapGitIncludeOrder = map[string]int{"locals_def": 1, "locals_imp": 2, "macros": 3, "testclasses": 4}

// sortedIncludeKeys returns the abapGit include names of an object in write
// order; names outside the known set sort last, by name.
func sortedIncludeKeys(includes map[string]string) []string {
	keys := make([]string, 0, len(includes))
	for k := range includes {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		oi, oki := abapGitIncludeOrder[keys[i]]
		oj, okj := abapGitIncludeOrder[keys[j]]
		if oki != okj {
			return oki
		}
		if oi != oj {
			return oi < oj
		}
		return keys[i] < keys[j]
	})
	return keys
}

func joinIncludeList(names []string) string {
	if len(names) == 0 {
		return ""
	}
	return "," + strings.Join(names, ",")
}

// writeClassIncludesLocked writes every include of a class from the archive
// (locals_def, locals_imp, macros, testclasses) while the caller holds the
// class's lock, through the client's gated include write. It returns the
// abapGit names of the includes written and one line per include that was
// not, so none is dropped silently.
func (s *Server) writeClassIncludesLocked(ctx context.Context, obj deps.DeploymentObject, lockHandle, transport string) (written, failures []string) {
	for _, key := range sortedIncludeKeys(obj.Includes) {
		include, ok := adt.ClassIncludeForAbapGitSuffix(key)
		if !ok {
			failures = append(failures, fmt.Sprintf("include %q not written: no ADT include for this abapGit file", key))
			continue
		}
		created, err := s.adtClient.WriteClassIncludeLocked(ctx, obj.Name, include, obj.Includes[key], lockHandle, transport)
		if err != nil {
			note := ""
			if created {
				note = " (the testclasses include was created, but the write after it failed)"
			}
			failures = append(failures, fmt.Sprintf("include %s (%s) not written: %v%s", key, include, err, note))
			continue
		}
		written = append(written, key)
	}
	return written, failures
}
