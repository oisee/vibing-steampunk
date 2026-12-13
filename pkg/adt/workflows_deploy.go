package adt

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"strings"
)

// --- File-Based Deployment Workflows ---

// DeployResult contains the result of a file deployment operation.
type DeployResult struct {
	// Transport is the request the write went under, and TransportNote
	// says how it was chosen when the caller named none.
	Transport          string   `json:"transport,omitempty"`
	TransportNote      string   `json:"transportNote,omitempty"`
	ObjectURL          string   `json:"objectUrl"`
	ObjectName         string   `json:"objectName"`
	ObjectType         string   `json:"objectType"`
	FilePath           string   `json:"filePath"`
	Success            bool     `json:"success"`
	Created            bool     `json:"created"` // true if created, false if updated
	SyntaxErrors       []string `json:"syntaxErrors,omitempty"`
	SyntaxWarnings     []string `json:"syntaxWarnings,omitempty"`
	Errors             []string `json:"errors,omitempty"`
	ExpectedSourceHash string   `json:"expectedSourceHash,omitempty"`
	TargetSourceHash   string   `json:"targetSourceHash,omitempty"`
	VerifiedSourceHash string   `json:"verifiedSourceHash,omitempty"`
	Message            string   `json:"message,omitempty"`
	// ActivationFailed is set only when the source was written and activation
	// alone failed. Callers that follow up on a written object (the
	// description update) read this, not ObjectURL, which a refusal carries too.
	ActivationFailed bool `json:"-"`
}

// blockingSyntaxErrors returns the check run messages that stop a write:
// severity E, A or X. Warnings and infos do not, as in WriteSource.
func blockingSyntaxErrors(results []SyntaxCheckResult) []SyntaxCheckResult {
	var blocking []SyntaxCheckResult
	for _, r := range results {
		if isBlockingSeverity(r.Severity) {
			blocking = append(blocking, r)
		}
	}
	return blocking
}

func isBlockingSeverity(severity string) bool {
	return severity == "E" || severity == "A" || severity == "X"
}

// syntaxMessageLines formats check run messages as "Line N: text". With
// blocking set it keeps the messages that stop a write, otherwise the rest.
func syntaxMessageLines(results []SyntaxCheckResult, blocking bool) []string {
	var lines []string
	for _, r := range results {
		if isBlockingSeverity(r.Severity) == blocking {
			lines = append(lines, fmt.Sprintf("Line %d: %s", r.Line, r.Text))
		}
	}
	return lines
}

// DeployFromFileOptions configures an optional optimistic-concurrency guard
// for an existing object deployment.
type DeployFromFileOptions struct {
	ExpectedSourceHash string
	Description        string
}

// CreateFromFile creates a new ABAP object from a file and activates it.
//
// Workflow: Parse → Create → Lock → SyntaxCheck → Write → Unlock → Activate
//
// The function automatically detects the object type and name from the file extension
// and content. Supported file extensions: .clas.abap, .prog.abap, .intf.abap
//
// Example:
//
//	result, err := client.CreateFromFile(ctx, "/path/to/zcl_test.clas.abap", "$TMP", "")
func (c *Client) CreateFromFile(ctx context.Context, filePath, packageName, transport string) (result *DeployResult, err error) {
	return c.createFromFileWithOptions(ctx, filePath, packageName, transport, nil)
}

func (c *Client) createFromFileWithOptions(ctx context.Context, filePath, packageName, transport string, opts *DeployFromFileOptions) (result *DeployResult, err error) {
	var recovered bool
	defer func() {
		if recovered && result != nil {
			result.Message += " — " + sourceReadBackWarning
		}
	}()
	// Safety check
	if err := c.checkSafety(OpCreate, "CreateFromFile"); err != nil {
		return nil, err
	}

	// 1. Parse file to detect type and name
	info, err := ParseABAPFile(filePath)
	if err != nil {
		return nil, fmt.Errorf("parsing file: %w", err)
	}

	// 2. Read source code
	sourceBytes, err := os.ReadFile(filePath)
	if err != nil {
		return nil, fmt.Errorf("reading file: %w", err)
	}
	source := string(sourceBytes)
	description := info.Description
	if opts != nil && opts.Description != "" {
		description = opts.Description
	}

	// 3. Create object
	var chosen TransportChoice
	err = c.CreateObject(ctx, CreateObjectOptions{
		ObjectType:  info.ObjectType,
		Name:        info.ObjectName,
		ParentName:  info.ParentName, // For function modules: function group name
		Description: description,
		PackageName: packageName,
		Transport:   transport,
		Chosen:      &chosen,
	})
	if chosen.Transport != "" {
		transport = chosen.Transport
	}
	trNote := chosen.Reason
	if err != nil {
		return &DeployResult{
			FilePath:   filePath,
			ObjectName: info.ObjectName,
			ObjectType: string(info.ObjectType),
			Success:    false,
			Errors:     []string{fmt.Sprintf("create failed: %v", err)},
			Message:    fmt.Sprintf("Failed to create %s %s", info.ObjectType, info.ObjectName),
		}, nil
	}

	// 4. Build object URL
	objectURL, err := c.buildObjectURLWithParent(info.ObjectType, info.ObjectName, info.ParentName)
	if err != nil {
		return nil, err
	}

	// CreateObject accepted packageName against the whitelist and SAP put the
	// object there, so UpdateSource below need not resolve the same package
	// again — which it would do from inside the lock, ending the session the
	// lock handle belongs to (issue #91).
	ctx = withMutationPackageChecked(ctx, objectURL)

	// 5. Syntax check, before the lock and deliberately so. A syntax check does
	// not need one, and it is a *stateless* request: sent while a lock is held it
	// ends the stateful session the lock lives in, and the write that follows
	// fails with 423 InvalidLockHandle. EditSource has always had this order;
	// the deploy path did not, which is where the 423 reports came from.
	syntaxErrors, err := c.SyntaxCheck(ctx, objectURL, source)
	if err != nil {
		return &DeployResult{
			FilePath:   filePath,
			ObjectURL:  objectURL,
			ObjectName: info.ObjectName,
			ObjectType: string(info.ObjectType),
			Success:    false,
			Errors:     []string{fmt.Sprintf("syntax check failed: %v", err)},
			Message:    fmt.Sprintf("Object created but syntax check failed: %v", err),
		}, nil
	}

	// 6. Lock object
	lockResult, err := c.LockObject(ctx, objectURL, "MODIFY", transport)
	if err != nil {
		return &DeployResult{
			FilePath:   filePath,
			ObjectURL:  objectURL,
			ObjectName: info.ObjectName,
			ObjectType: string(info.ObjectType),
			Success:    false,
			Errors:     []string{fmt.Sprintf("lock failed: %v", err)},
			Message:    fmt.Sprintf("Object created but failed to lock: %v", err),
		}, nil
	}

	// Ensure unlock on any error, detached from ctx's cancellation (issue #91/#166).
	unlocked := false
	// unlockRetried marks a failed unlock after the write: the release below
	// is then its retry, on a context detached from ctx (an expired call
	// deadline fails the first UNLOCK before it leaves the process).
	unlockRetried := false
	defer func() {
		if !unlocked {
			if unlockErr := c.releaseLockAfterFailure(ctx, objectURL, lockResult.LockHandle); unlockErr != nil && result != nil {
				result.Message = fmt.Sprintf("%s — %s", result.Message, strandedLockAdvice(objectURL, unlockErr))
			} else if unlockErr == nil && unlockRetried && result != nil {
				result.Message += " — the lock was released on a retry"
			}
		}
	}()

	// Only errors stop the write; warnings are reported in the result.
	blocking := blockingSyntaxErrors(syntaxErrors)
	syntaxWarnings := syntaxMessageLines(syntaxErrors, false)
	if len(blocking) > 0 {
		return &DeployResult{
			FilePath:       filePath,
			ObjectURL:      objectURL,
			ObjectName:     info.ObjectName,
			ObjectType:     string(info.ObjectType),
			Success:        false,
			SyntaxErrors:   syntaxMessageLines(blocking, true),
			SyntaxWarnings: syntaxWarnings,
			Message:        fmt.Sprintf("Object created but has %d syntax errors", len(blocking)),
		}, nil
	}

	// 7. Write source (need source URL, not object URL)
	sourceURL, err := c.buildSourceURL(info.ObjectType, info.ObjectName, info.ParentName)
	if err != nil {
		return nil, err
	}
	err = c.updateSourceAndRecord(ctx, sourceURL, source, lockResult.LockHandle, transport, &recovered)
	if err != nil {
		return &DeployResult{
			FilePath:   filePath,
			ObjectURL:  objectURL,
			ObjectName: info.ObjectName,
			ObjectType: string(info.ObjectType),
			Success:    false,
			Errors:     []string{fmt.Sprintf("write source failed: %v", err)},
			Message:    fmt.Sprintf("Object created but failed to write source: %v", err),
		}, nil
	}

	// 8. Unlock
	err = c.UnlockObject(ctx, objectURL, lockResult.LockHandle)
	if err == nil {
		unlocked = true
	} else {
		// Left to the deferred release, which retries detached from ctx.
		unlockRetried = true
	}
	if err != nil {
		return &DeployResult{
			FilePath:   filePath,
			ObjectURL:  objectURL,
			ObjectName: info.ObjectName,
			ObjectType: string(info.ObjectType),
			Success:    false,
			Errors:     []string{fmt.Sprintf("unlock failed: %v", err)},
			Message:    fmt.Sprintf("Source written but failed to unlock: %v", err),
		}, nil
	}

	// 9. Activate
	activation, err := c.Activate(ctx, objectURL, info.ObjectName)
	if err != nil {
		return &DeployResult{
			FilePath:         filePath,
			ObjectURL:        objectURL,
			ObjectName:       info.ObjectName,
			ObjectType:       string(info.ObjectType),
			Success:          false,
			Errors:           []string{fmt.Sprintf("activation failed: %v", err)},
			ActivationFailed: true,
			Message:          fmt.Sprintf("Source written but activation failed: %v", err),
		}, nil
	}
	// A refusal is not an err: SAP answers 200 and puts the reason in the
	// checklist. Reading only err reported "Successfully created and activated"
	// over an object left sitting inactive — the syntax check above catches most
	// of it, but only the source it was given, and activation is the step that
	// has the last word.
	if !activation.Success {
		return &DeployResult{
			FilePath:         filePath,
			ObjectURL:        objectURL,
			ObjectName:       info.ObjectName,
			ObjectType:       string(info.ObjectType),
			Success:          false,
			SyntaxErrors:     activation.ProblemLines(),
			ActivationFailed: true,
			Message:          fmt.Sprintf("Source written but %s %s did not activate", info.ObjectType, info.ObjectName),
		}, nil
	}

	return &DeployResult{
		FilePath:   filePath,
		ObjectURL:  objectURL,
		ObjectName: info.ObjectName,
		ObjectType: string(info.ObjectType),
		Success:    true,
		Transport:  transport, TransportNote: trNote,
		Created:        true,
		SyntaxWarnings: syntaxWarnings,
		Message:        fmt.Sprintf("Successfully created and activated %s %s from %s", info.ObjectType, info.ObjectName, filePath),
	}, nil
}

// UpdateFromFile updates an existing ABAP object from a file.
//
// Workflow: Parse → Lock → SyntaxCheck → Write → Unlock → Activate
//
// Example:
//
//	result, err := client.UpdateFromFile(ctx, "/path/to/zcl_test.clas.abap", "")
func (c *Client) UpdateFromFile(ctx context.Context, filePath, transport string) (*DeployResult, error) {
	return c.UpdateFromFileWithOptions(ctx, filePath, transport, nil)
}

// UpdateFromFileWithOptions is UpdateFromFile with an optional source version
// precondition. Its check happens after the object lock is acquired.
func (c *Client) UpdateFromFileWithOptions(ctx context.Context, filePath, transport string, opts *DeployFromFileOptions) (result *DeployResult, err error) {
	var recovered bool
	defer func() {
		if recovered && result != nil {
			result.Message += " — " + sourceReadBackWarning
		}
	}()
	if opts != nil {
		ctx = withExpectedSourceHash(ctx, opts.ExpectedSourceHash)
	}
	// Safety check
	if err := c.checkSafety(OpUpdate, "UpdateFromFile"); err != nil {
		return nil, err
	}

	// 1. Parse file to detect type and name
	info, err := ParseABAPFile(filePath)
	if err != nil {
		return nil, fmt.Errorf("parsing file: %w", err)
	}

	// Check if this is a class include (testclasses, locals_def, etc.)
	isClassInclude := info.ObjectType == ObjectTypeClass &&
		info.ClassIncludeType != "" &&
		info.ClassIncludeType != ClassIncludeMain

	// 2. Read source code
	sourceBytes, err := os.ReadFile(filePath)
	if err != nil {
		return nil, fmt.Errorf("reading file: %w", err)
	}
	source := string(sourceBytes)

	// 3. Build object URL (for class includes, this is the parent class URL).
	// The parent goes with it: DeployFromFile delegates here whenever the object
	// already exists, so dropping it made every update of a function module fail.
	objectURL, err := c.buildObjectURLWithParent(info.ObjectType, info.ObjectName, info.ParentName)
	if err != nil {
		return nil, err
	}

	// The full mutation gate for the object, run here — above the lock — for
	// the same reason the syntax check moved above it: the package lookup it
	// performs is a stateless request, and the write under the lock would
	// otherwise trigger it mid-window and lose the handle (issue #91).
	// UpdateFromFile previously only ran the op-type check, so this also
	// closes the path's package check rather than leaving it to the inner
	// mutator.
	ctx, err = c.gateAndMark(ctx, MutationContext{
		Op:        OpUpdate,
		OpName:    "UpdateFromFile",
		ObjectURL: objectURL,
		Transport: transport,
	})
	if err != nil {
		return nil, err
	}

	// 4. Syntax check first — see the note above: a stateless request sent while
	// the object is locked ends the session the lock belongs to.
	var syntaxWarnings []string
	if !isClassInclude {
		syntaxErrors, err := c.SyntaxCheck(ctx, objectURL, source)
		if err != nil {
			return &DeployResult{
				FilePath:   filePath,
				ObjectURL:  objectURL,
				ObjectName: info.ObjectName,
				ObjectType: string(info.ObjectType),
				Success:    false,
				Errors:     []string{fmt.Sprintf("syntax check failed: %v", err)},
				Message:    fmt.Sprintf("Syntax check failed: %v", err),
			}, nil
		}
		// Only errors stop the write; warnings are reported in the result.
		blocking := blockingSyntaxErrors(syntaxErrors)
		syntaxWarnings = syntaxMessageLines(syntaxErrors, false)
		if len(blocking) > 0 {
			return &DeployResult{
				FilePath:       filePath,
				ObjectURL:      objectURL,
				ObjectName:     info.ObjectName,
				ObjectType:     string(info.ObjectType),
				Success:        false,
				SyntaxErrors:   syntaxMessageLines(blocking, true),
				SyntaxWarnings: syntaxWarnings,
				Message:        fmt.Sprintf("Source has %d syntax errors", len(blocking)),
			}, nil
		}
	}

	// 5. Lock object
	trPlan := c.planTransport(ctx, transport, objectURL, "")
	lockResult, err := c.LockObject(ctx, objectURL, "MODIFY", trPlan.lockCorrNr(transport))
	if err != nil {
		return &DeployResult{
			FilePath:   filePath,
			ObjectURL:  objectURL,
			ObjectName: info.ObjectName,
			ObjectType: string(info.ObjectType),
			Success:    false,
			Errors:     []string{fmt.Sprintf("lock failed: %v", err)},
			Message:    fmt.Sprintf("Failed to lock object: %v", err),
		}, nil
	}

	// Ensure unlock on any error, detached from ctx's cancellation (issue #91/#166).
	unlocked := false
	// unlockRetried marks a failed unlock after the write: the release below
	// is then its retry, on a context detached from ctx (an expired call
	// deadline fails the first UNLOCK before it leaves the process).
	unlockRetried := false
	defer func() {
		if !unlocked {
			if unlockErr := c.releaseLockAfterFailure(ctx, objectURL, lockResult.LockHandle); unlockErr != nil && result != nil {
				result.Message = fmt.Sprintf("%s — %s", result.Message, strandedLockAdvice(objectURL, unlockErr))
			} else if unlockErr == nil && unlockRetried && result != nil {
				result.Message += " — the lock was released on a retry"
			}
		}
	}()

	// Reuse the request the object is already bound to when the caller supplied no
	// transport, so an already-captured object is not rejected with a spurious 409
	// (issue #144). Re-checks transportable-edit policy on the resolved request.
	var trNote string
	transport, trNote, err = c.resolveWriteTransportFor(trPlan, transport, lockResult.CorrNr, "UpdateFromFile")
	if err != nil {
		return &DeployResult{
			FilePath:   filePath,
			ObjectURL:  objectURL,
			ObjectName: info.ObjectName,
			ObjectType: string(info.ObjectType),
			Success:    false,
			Errors:     []string{fmt.Sprintf("transportable-edit check failed: %v", err)},
			Message:    fmt.Sprintf("Transportable-edit check failed: %v", err),
		}, nil
	}

	// 6. Write source
	if isClassInclude {
		// For class includes, use UpdateClassInclude
		// First try to update - if fails with 404, create the include first
		err = c.UpdateClassInclude(ctx, info.ObjectName, info.ClassIncludeType, source, lockResult.LockHandle, transport)
		if err != nil {
			// Try to create the include first (for testclasses)
			if info.ClassIncludeType == ClassIncludeTestClasses {
				createErr := c.CreateTestInclude(ctx, info.ObjectName, lockResult.LockHandle, transport)
				if createErr == nil {
					// Retry update
					err = c.UpdateClassInclude(ctx, info.ObjectName, info.ClassIncludeType, source, lockResult.LockHandle, transport)
				}
			}
		}
		if err != nil {
			return &DeployResult{
				FilePath:   filePath,
				ObjectURL:  objectURL,
				ObjectName: info.ObjectName,
				ObjectType: fmt.Sprintf("%s.%s", info.ObjectType, info.ClassIncludeType),
				Success:    false,
				Errors:     []string{fmt.Sprintf("write class include failed: %v", err)},
				Message:    fmt.Sprintf("Failed to write class include: %v", err),
			}, nil
		}
	} else {
		// Regular source update
		sourceURL, err := c.buildSourceURL(info.ObjectType, info.ObjectName, info.ParentName)
		if err != nil {
			return nil, err
		}
		err = c.updateSourceAndRecord(ctx, sourceURL, source, lockResult.LockHandle, transport, &recovered)
		if err != nil {
			return &DeployResult{
				FilePath:   filePath,
				ObjectURL:  objectURL,
				ObjectName: info.ObjectName,
				ObjectType: string(info.ObjectType),
				Success:    false,
				Errors:     []string{fmt.Sprintf("write source failed: %v", err)},
				Message:    fmt.Sprintf("Failed to write source: %v", err),
			}, nil
		}
	}

	// 7. Unlock
	err = c.UnlockObject(ctx, objectURL, lockResult.LockHandle)
	if err == nil {
		unlocked = true
	} else {
		// Left to the deferred release, which retries detached from ctx.
		unlockRetried = true
	}
	if err != nil {
		return &DeployResult{
			FilePath:   filePath,
			ObjectURL:  objectURL,
			ObjectName: info.ObjectName,
			ObjectType: string(info.ObjectType),
			Success:    false,
			Errors:     []string{fmt.Sprintf("unlock failed: %v", err)},
			Message:    fmt.Sprintf("Source written but failed to unlock: %v", err),
		}, nil
	}

	// 8. Activate
	activation, err := c.Activate(ctx, objectURL, info.ObjectName)
	if err != nil {
		return &DeployResult{
			FilePath:         filePath,
			ObjectURL:        objectURL,
			ObjectName:       info.ObjectName,
			ObjectType:       string(info.ObjectType),
			Success:          false,
			Errors:           []string{fmt.Sprintf("activation failed: %v", err)},
			ActivationFailed: true,
			Message:          fmt.Sprintf("Source written but activation failed: %v", err),
		}, nil
	}
	// Same trap as in CreateFromFile: the refusal arrives inside a 200, and an
	// update that leaves the object inactive has overwritten working source with
	// source that does not compile. That is the last moment anyone would want it
	// reported as a success.
	if !activation.Success {
		return &DeployResult{
			FilePath:         filePath,
			ObjectURL:        objectURL,
			ObjectName:       info.ObjectName,
			ObjectType:       string(info.ObjectType),
			Success:          false,
			SyntaxErrors:     activation.ProblemLines(),
			ActivationFailed: true,
			Message:          fmt.Sprintf("Source written but %s %s did not activate", info.ObjectType, info.ObjectName),
		}, nil
	}

	// Build result message
	objTypeStr := string(info.ObjectType)
	if isClassInclude {
		objTypeStr = fmt.Sprintf("%s.%s", info.ObjectType, info.ClassIncludeType)
	}

	result = &DeployResult{
		FilePath:       filePath,
		ObjectURL:      objectURL,
		ObjectName:     info.ObjectName,
		ObjectType:     objTypeStr,
		Success:        true,
		Transport:      transport,
		TransportNote:  trNote,
		Created:        false,
		SyntaxWarnings: syntaxWarnings,
		Message:        fmt.Sprintf("Successfully updated and activated %s %s from %s", objTypeStr, info.ObjectName, filePath),
	}
	if opts == nil || opts.ExpectedSourceHash == "" {
		return result, nil
	}
	result.ExpectedSourceHash = opts.ExpectedSourceHash
	result.TargetSourceHash = SourceHash(source)
	verificationURL, verifyURLErr := c.buildSourceURL(info.ObjectType, info.ObjectName, info.ParentName)
	if isClassInclude {
		verificationURL = GetClassIncludeSourceURL(info.ObjectName, info.ClassIncludeType)
		verifyURLErr = nil
	}
	if verifyURLErr != nil {
		result.Success = false
		result.Message = fmt.Sprintf("Source was written and activated, but post-write verification could not resolve its source URL: %v. Do not retry blindly.", verifyURLErr)
		return result, nil
	}
	resp, verifyErr := c.transport.Request(ctx, verificationURL, &RequestOptions{Method: "GET", Accept: "text/plain"})
	if verifyErr != nil {
		result.Success = false
		result.Message = fmt.Sprintf("Source was written and activated, but post-write verification could not read it: %v. Do not retry blindly.", verifyErr)
		return result, nil
	}
	result.VerifiedSourceHash = SourceHash(string(resp.Body))
	if result.VerifiedSourceHash != result.TargetSourceHash {
		result.Success = false
		result.Message = fmt.Sprintf("Source was written and activated, but post-write verification differs (target %s, actual %s). Do not retry blindly.", result.TargetSourceHash, result.VerifiedSourceHash)
	}
	return result, nil
}

// DeployFromFile intelligently creates or updates an object from a file.
//
// Workflow: Parse → CheckExists → CreateFromFile OR UpdateFromFile
//
// This is the recommended method for deploying ABAP objects from files as it
// automatically determines whether to create a new object or update an existing one.
//
// Supports class includes (.clas.testclasses.abap, .clas.locals_def.abap, etc.)
// For class includes, the parent class must already exist.
//
// Example:
//
//	result, err := client.DeployFromFile(ctx, "/path/to/zcl_test.clas.abap", "$TMP", "")
//	result, err := client.DeployFromFile(ctx, "/path/to/zcl_test.clas.testclasses.abap", "$TMP", "")
func (c *Client) DeployFromFile(ctx context.Context, filePath, packageName, transport string) (*DeployResult, error) {
	return c.DeployFromFileWithOptions(ctx, filePath, packageName, transport, nil)
}

// DeployFromFileWithOptions preserves DeployFromFile's create-or-update
// behaviour while allowing an existing-object update to be version guarded.
func (c *Client) DeployFromFileWithOptions(ctx context.Context, filePath, packageName, transport string, opts *DeployFromFileOptions) (*DeployResult, error) {
	// 1. Parse file
	info, err := ParseABAPFile(filePath)
	if err != nil {
		return nil, fmt.Errorf("parsing file: %w", err)
	}

	// Check if this is a class include
	isClassInclude := info.ObjectType == ObjectTypeClass &&
		info.ClassIncludeType != "" &&
		info.ClassIncludeType != ClassIncludeMain

	// Check if this is a function module (requires parent function group)
	isFunctionModule := info.ObjectType == ObjectTypeFunctionMod

	// 2. Check if object exists
	objectURL, err := c.buildObjectURLWithParent(info.ObjectType, info.ObjectName, info.ParentName)
	if err != nil {
		if isFunctionModule && info.ParentName == "" {
			return nil, fmt.Errorf("function module file must name its group: {fugr_name}.fugr.{func_name}.abap or {fugr_name}.fugr.{func_name}.func.abap")
		}
		return nil, err
	}

	// Try to get object (if 404, doesn't exist). The object resource speaks
	// its own vocabulary; asking for text/plain got a 406 from some
	// releases, which read as "inconclusive" and failed the deploy.
	_, err = c.transport.Request(ctx, objectURL, &RequestOptions{
		Method: "GET",
		Accept: "*/*",
	})

	if err != nil {
		// Check if it's specifically a 404 Not Found error
		if IsNotFoundError(err) {
			// Object doesn't exist
			if isClassInclude {
				// For class includes, the parent class must exist
				return &DeployResult{
					FilePath:   filePath,
					ObjectURL:  objectURL,
					ObjectName: info.ObjectName,
					ObjectType: fmt.Sprintf("%s.%s", info.ObjectType, info.ClassIncludeType),
					Success:    false,
					Errors:     []string{"parent class does not exist"},
					Message:    fmt.Sprintf("Cannot deploy class include: parent class %s does not exist. Create the class first.", info.ObjectName),
				}, nil
			}
			// Regular object - create it
			if opts != nil && opts.ExpectedSourceHash != "" {
				return nil, fmt.Errorf("expected_source_hash is only valid when updating an existing object")
			}
			return c.createFromFileWithOptions(ctx, filePath, packageName, transport, opts)
		}
		// Authentication, network and server failures are inconclusive. Do not
		// turn them into an update attempt; fail closed before locking or writing.
		return nil, fmt.Errorf("checking whether %s %s exists: %w", info.ObjectType, info.ObjectName, err)
	}

	// Object exists - update it (handles both regular objects and class includes)
	return c.UpdateFromFileWithOptions(ctx, filePath, transport, opts)
}

// buildObjectURL constructs the ADT URL for an object type and name
func (c *Client) buildObjectURL(objType CreatableObjectType, name string) (string, error) {
	return c.buildObjectURLWithParent(objType, name, "")
}

// buildObjectURLWithParent constructs the ADT URL for an object type with optional parent
func (c *Client) buildObjectURLWithParent(objType CreatableObjectType, name, parentName string) (string, error) {
	// RAP sources keep the lowercase name GetObjectURL gives them, namespace
	// or not; only the classic types are addressed in uppercase when the name
	// carries a /NAMESPACE/.
	rapName := url.PathEscape(strings.ToLower(name))
	if strings.Contains(name, "/") {
		name = strings.ToUpper(name)
	} else {
		name = strings.ToLower(name)
	}
	// URL encode to handle namespaced objects like /DMO/...
	encodedName := url.PathEscape(name)
	switch objType {
	case ObjectTypeClass:
		return fmt.Sprintf("/sap/bc/adt/oo/classes/%s", encodedName), nil
	case ObjectTypeProgram:
		return fmt.Sprintf("/sap/bc/adt/programs/programs/%s", encodedName), nil
	case ObjectTypeInterface:
		return fmt.Sprintf("/sap/bc/adt/oo/interfaces/%s", encodedName), nil
	case ObjectTypeFunctionGroup:
		return fmt.Sprintf("/sap/bc/adt/functions/groups/%s", encodedName), nil
	case ObjectTypeFunctionMod:
		if parentName == "" {
			return "", fmt.Errorf("function module requires parent function group name")
		}
		if strings.Contains(parentName, "/") {
			parentName = strings.ToUpper(parentName)
		} else {
			parentName = strings.ToLower(parentName)
		}
		encodedParent := url.PathEscape(parentName)
		return fmt.Sprintf("/sap/bc/adt/functions/groups/%s/fmodules/%s", encodedParent, encodedName), nil
	case ObjectTypeInclude:
		return fmt.Sprintf("/sap/bc/adt/programs/includes/%s", encodedName), nil
	// RAP object types
	case ObjectTypeDDLS:
		return fmt.Sprintf("/sap/bc/adt/ddic/ddl/sources/%s", rapName), nil
	case ObjectTypeBDEF:
		return fmt.Sprintf("/sap/bc/adt/bo/behaviordefinitions/%s", rapName), nil
	case ObjectTypeSRVD:
		return fmt.Sprintf("/sap/bc/adt/ddic/srvd/sources/%s", rapName), nil
	default:
		return "", fmt.Errorf("unsupported object type for URL building: %s", objType)
	}
}

// buildSourceURL constructs the source URL for an object (object URL + /source/main).
//
// The parent is not optional for every type: a function module lives under its
// group and is addressable no other way. This used to drop it, so a module
// parsed correctly out of {group}.fugr.{name}.func.abap — group and all —
// failed with "function module requires parent function group name", the one
// thing the filename had just supplied.
func (c *Client) buildSourceURL(objType CreatableObjectType, name, parentName string) (string, error) {
	objectURL, err := c.buildObjectURLWithParent(objType, name, parentName)
	if err != nil {
		return "", err
	}
	return objectURL + "/source/main", nil
}
