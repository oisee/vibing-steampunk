package adt

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"unicode/utf8"
)

// --- Workflow Tools ---
// These tools combine multiple operations into atomic workflows for simpler usage.

// WriteProgramResult represents the result of writing a program.
type WriteProgramResult struct {
	// Transport is the request the write went under, and TransportNote
	// says how it was chosen when the caller named none.
	Transport     string              `json:"transport,omitempty"`
	TransportNote string              `json:"transportNote,omitempty"`
	Success       bool                `json:"success"`
	ProgramName   string              `json:"programName"`
	ObjectURL     string              `json:"objectUrl"`
	SyntaxErrors  []SyntaxCheckResult `json:"syntaxErrors,omitempty"`
	Activation    *ActivationResult   `json:"activation,omitempty"`
	Message       string              `json:"message,omitempty"`
}

// WriteProgram performs Lock -> SyntaxCheck -> UpdateSource -> Unlock -> Activate workflow.
// This is a convenience method for updating existing programs.
func (c *Client) WriteProgram(ctx context.Context, programName string, source string, transport string) (*WriteProgramResult, error) {
	programName = strings.ToUpper(programName)
	objectURL := fmt.Sprintf("/sap/bc/adt/programs/programs/%s", url.PathEscape(programName))
	sourceURL := objectURL + "/source/main"

	// Unified mutation policy gate (op type + package + transport). The
	// returned context carries the mark that stops UpdateSource resolving the
	// same package again from inside the lock window (issue #91).
	ctx, err := c.gateAndMark(ctx, MutationContext{
		Op:        OpWorkflow,
		OpName:    "WriteProgram",
		ObjectURL: objectURL,
		Transport: transport,
	})
	if err != nil {
		return nil, err
	}

	result := &WriteProgramResult{
		ProgramName: programName,
		ObjectURL:   objectURL,
	}
	var recovered bool
	defer func() {
		if recovered {
			result.Message += " — " + sourceReadBackWarning
		}
	}()

	// Step 1: Syntax check before making changes
	syntaxErrors, err := c.SyntaxCheck(ctx, objectURL, source)
	if err != nil {
		result.Message = fmt.Sprintf("Syntax check failed: %v", err)
		return result, nil
	}

	// Check for syntax errors
	for _, se := range syntaxErrors {
		if se.Severity == "E" || se.Severity == "A" || se.Severity == "X" {
			result.SyntaxErrors = syntaxErrors
			result.Message = "Source has syntax errors - not saved"
			return result, nil
		}
	}
	result.SyntaxErrors = syntaxErrors // Include warnings if any

	// Step 2: Lock the object
	trPlan := c.planTransport(ctx, transport, objectURL, "")
	lock, err := c.LockObject(ctx, objectURL, "MODIFY", trPlan.lockCorrNr(transport))
	if err != nil {
		result.Message = fmt.Sprintf("Failed to lock object: %v", err)
		return result, nil
	}

	// Ensure we unlock on any error
	held := c.holdLock(objectURL, lock.LockHandle)
	defer held.releaseOnReturn(ctx, &result.Message)

	// Reuse the request the object is already bound to when the caller supplied no
	// transport, so an already-captured object is not rejected with a spurious 409
	// (issue #144). Re-checks transportable-edit policy on the resolved request.
	var trNote string
	transport, trNote, err = c.resolveWriteTransportFor(trPlan, transport, lock.CorrNr, "WriteProgram")
	if err != nil {
		result.Message = fmt.Sprintf("Transportable-edit check failed: %v", err)
		return result, nil
	}
	result.Transport, result.TransportNote = transport, trNote

	// Step 3: Update source
	recovered, err = c.updateSourceWithReadBack(ctx, sourceURL, source, lock.LockHandle, transport)
	if err != nil {
		result.Message = fmt.Sprintf("Failed to update source: %v", err)
		return result, nil
	}

	// Step 4: Unlock before activation (SAP requirement)
	err = held.unlock(ctx)
	if err != nil {
		result.Message = fmt.Sprintf("Failed to unlock object: %v", err)
		return result, nil
	}

	// Step 5: Activate
	activation, err := c.Activate(ctx, objectURL, programName)
	if err != nil {
		result.Message = fmt.Sprintf("Failed to activate: %v", err)
		result.Activation = activation
		return result, nil
	}

	result.Activation = activation
	if activation.Success {
		result.Success = true
		result.Message = "Program updated and activated successfully"
	} else {
		result.Message = "Activation failed - check activation messages"
	}

	return result, nil
}

// WriteIncludeResult represents the result of writing an ABAP include.
type WriteIncludeResult struct {
	Success      bool                `json:"success"`
	IncludeName  string              `json:"includeName"`
	ObjectURL    string              `json:"objectUrl"`
	SyntaxErrors []SyntaxCheckResult `json:"syntaxErrors,omitempty"`
	Activation   *ActivationResult   `json:"activation,omitempty"`
	Message      string              `json:"message,omitempty"`
}

// WriteInclude performs Lock -> SyntaxCheck -> UpdateSource -> Unlock -> Activate for an ABAP include.
func (c *Client) WriteInclude(ctx context.Context, includeName string, source string, transport string) (*WriteIncludeResult, error) {
	includeName = strings.ToUpper(includeName)
	objectURL := fmt.Sprintf("/sap/bc/adt/programs/includes/%s", url.PathEscape(includeName))
	sourceURL := objectURL + "/source/main"

	if err := c.checkMutation(ctx, MutationContext{
		Op:        OpWorkflow,
		OpName:    "WriteInclude",
		ObjectURL: objectURL,
		Transport: transport,
	}); err != nil {
		return nil, err
	}

	result := &WriteIncludeResult{
		IncludeName: includeName,
		ObjectURL:   objectURL,
	}
	var recovered bool
	defer func() {
		if recovered {
			result.Message += " — " + sourceReadBackWarning
		}
	}()

	syntaxErrors, err := c.SyntaxCheck(ctx, objectURL, source)
	if err != nil {
		result.Message = fmt.Sprintf("Syntax check failed: %v", err)
		return result, nil
	}
	for _, se := range syntaxErrors {
		if se.Severity == "E" || se.Severity == "A" || se.Severity == "X" {
			result.SyntaxErrors = syntaxErrors
			result.Message = "Source has syntax errors - not saved"
			return result, nil
		}
	}
	result.SyntaxErrors = syntaxErrors

	lock, err := c.LockObject(ctx, objectURL, "MODIFY", transport)
	if err != nil {
		result.Message = fmt.Sprintf("Failed to lock object: %v", err)
		return result, nil
	}
	held := c.holdLock(objectURL, lock.LockHandle)
	defer held.releaseOnReturn(ctx, &result.Message)

	if recovered, err = c.updateSourceWithReadBack(ctx, sourceURL, source, lock.LockHandle, transport); err != nil {
		result.Message = fmt.Sprintf("Failed to update source: %v", err)
		return result, nil
	}

	if err = held.unlock(ctx); err != nil {
		result.Message = fmt.Sprintf("Failed to unlock object: %v", err)
		return result, nil
	}

	activation, err := c.Activate(ctx, objectURL, includeName)
	if err != nil {
		result.Message = fmt.Sprintf("Failed to activate: %v", err)
		result.Activation = activation
		return result, nil
	}

	result.Activation = activation
	if activation.Success {
		result.Success = true
		result.Message = "Include updated and activated successfully"
	} else {
		result.Message = "Activation failed - check activation messages"
	}
	return result, nil
}

// WriteClassResult represents the result of writing a class.
type WriteClassResult struct {
	// Transport is the request the write went under, and TransportNote
	// says how it was chosen when the caller named none.
	Transport     string              `json:"transport,omitempty"`
	TransportNote string              `json:"transportNote,omitempty"`
	Success       bool                `json:"success"`
	ClassName     string              `json:"className"`
	ObjectURL     string              `json:"objectUrl"`
	SyntaxErrors  []SyntaxCheckResult `json:"syntaxErrors,omitempty"`
	Activation    *ActivationResult   `json:"activation,omitempty"`
	Message       string              `json:"message,omitempty"`
}

// WriteClass performs Lock -> SyntaxCheck -> UpdateSource -> Unlock -> Activate workflow for classes.
func (c *Client) WriteClass(ctx context.Context, className string, source string, transport string) (*WriteClassResult, error) {
	className = strings.ToUpper(className)
	objectURL := fmt.Sprintf("/sap/bc/adt/oo/classes/%s", url.PathEscape(className))
	sourceURL := objectURL + "/source/main"

	// Unified mutation policy gate (op type + package + transport). The
	// returned context carries the mark that stops UpdateSource resolving the
	// same package again from inside the lock window (issue #91).
	ctx, err := c.gateAndMark(ctx, MutationContext{
		Op:        OpWorkflow,
		OpName:    "WriteClass",
		ObjectURL: objectURL,
		Transport: transport,
	})
	if err != nil {
		return nil, err
	}

	result := &WriteClassResult{
		ClassName: className,
		ObjectURL: objectURL,
	}
	var recovered bool
	defer func() {
		if recovered {
			result.Message += " — " + sourceReadBackWarning
		}
	}()

	// Step 1: Syntax check
	syntaxErrors, err := c.SyntaxCheck(ctx, objectURL, source)
	if err != nil {
		result.Message = fmt.Sprintf("Syntax check failed: %v", err)
		return result, nil
	}

	// Check for syntax errors
	for _, se := range syntaxErrors {
		if se.Severity == "E" || se.Severity == "A" || se.Severity == "X" {
			result.SyntaxErrors = syntaxErrors
			result.Message = "Source has syntax errors - not saved"
			return result, nil
		}
	}
	result.SyntaxErrors = syntaxErrors

	// Step 2: Lock
	trPlan := c.planTransport(ctx, transport, objectURL, "")
	lock, err := c.LockObject(ctx, objectURL, "MODIFY", trPlan.lockCorrNr(transport))
	if err != nil {
		result.Message = fmt.Sprintf("Failed to lock object: %v", err)
		return result, nil
	}

	held := c.holdLock(objectURL, lock.LockHandle)
	defer held.releaseOnReturn(ctx, &result.Message)

	// Reuse the request the object is already bound to when the caller supplied no
	// transport, so an already-captured object is not rejected with a spurious 409
	// (issue #144). Re-checks transportable-edit policy on the resolved request.
	var trNote string
	transport, trNote, err = c.resolveWriteTransportFor(trPlan, transport, lock.CorrNr, "WriteClass")
	if err != nil {
		result.Message = fmt.Sprintf("Transportable-edit check failed: %v", err)
		return result, nil
	}
	result.Transport, result.TransportNote = transport, trNote

	// Step 3: Update source
	recovered, err = c.updateSourceWithReadBack(ctx, sourceURL, source, lock.LockHandle, transport)
	if err != nil {
		result.Message = fmt.Sprintf("Failed to update source: %v", err)
		return result, nil
	}

	// Step 4: Unlock
	err = held.unlock(ctx)
	if err != nil {
		result.Message = fmt.Sprintf("Failed to unlock object: %v", err)
		return result, nil
	}

	// Step 5: Activate
	activation, err := c.Activate(ctx, objectURL, className)
	if err != nil {
		result.Message = fmt.Sprintf("Failed to activate: %v", err)
		result.Activation = activation
		return result, nil
	}

	result.Activation = activation
	if activation.Success {
		result.Success = true
		result.Message = "Class updated and activated successfully"
	} else {
		result.Message = "Activation failed - check activation messages"
	}

	return result, nil
}

// CreateProgramResult represents the result of creating a program.
type CreateProgramResult struct {
	// Transport is the request the write went under, and TransportNote
	// says how it was chosen when the caller named none.
	Transport     string              `json:"transport,omitempty"`
	TransportNote string              `json:"transportNote,omitempty"`
	Success       bool                `json:"success"`
	ProgramName   string              `json:"programName"`
	ObjectURL     string              `json:"objectUrl"`
	SyntaxErrors  []SyntaxCheckResult `json:"syntaxErrors,omitempty"`
	Activation    *ActivationResult   `json:"activation,omitempty"`
	Message       string              `json:"message,omitempty"`
}

// CreateAndActivateProgram creates a new program with source code and activates it.
// Workflow: CreateObject -> Lock -> UpdateSource -> Unlock -> Activate
func (c *Client) CreateAndActivateProgram(ctx context.Context, programName string, description string, packageName string, source string, transport string) (*CreateProgramResult, error) {
	programName = strings.ToUpper(programName)
	packageName = strings.ToUpper(packageName)

	// Unified mutation policy gate (op type + package + transport)
	if err := c.checkMutation(ctx, MutationContext{
		Op:        OpWorkflow,
		OpName:    "CreateAndActivateProgram",
		Package:   packageName,
		Transport: transport,
	}); err != nil {
		return nil, err
	}

	objectURL := fmt.Sprintf("/sap/bc/adt/programs/programs/%s", url.PathEscape(programName))
	sourceURL := objectURL + "/source/main"

	result := &CreateProgramResult{
		ProgramName: programName,
		ObjectURL:   objectURL,
	}
	var recovered bool
	defer func() {
		if recovered {
			result.Message += " — " + sourceReadBackWarning
		}
	}()

	// Step 1: Create the program
	var chosen TransportChoice
	err := c.CreateObject(ctx, CreateObjectOptions{
		ObjectType:  ObjectTypeProgram,
		Name:        programName,
		Description: description,
		PackageName: packageName,
		Transport:   transport,
		Chosen:      &chosen,
	})
	if err != nil {
		result.Message = fmt.Sprintf("Failed to create program: %v", err)
		return result, nil
	}
	if chosen.Transport != "" {
		transport = chosen.Transport
	}
	result.Transport, result.TransportNote = transport, chosen.Reason

	// The gate above accepted packageName, and CreateObject gated it a second
	// time before asking SAP to put the program there — so the program's
	// package is a package the whitelist allows. Record that for the object,
	// or UpdateSource resolves it again from inside the lock (issue #91).
	ctx = withMutationPackageChecked(ctx, objectURL)

	// Step 2: Lock
	lock, err := c.LockObject(ctx, objectURL, "MODIFY", transport)
	if err != nil {
		result.Message = fmt.Sprintf("Failed to lock object: %v", err)
		return result, nil
	}

	held := c.holdLock(objectURL, lock.LockHandle)
	defer held.releaseOnReturn(ctx, &result.Message)

	// Step 3: Update source
	recovered, err = c.updateSourceWithReadBack(ctx, sourceURL, source, lock.LockHandle, transport)
	if err != nil {
		result.Message = fmt.Sprintf("Failed to update source: %v", err)
		return result, nil
	}

	// Step 4: Unlock
	err = held.unlock(ctx)
	if err != nil {
		result.Message = fmt.Sprintf("Failed to unlock object: %v", err)
		return result, nil
	}

	// Step 5: Activate
	activation, err := c.Activate(ctx, objectURL, programName)
	if err != nil {
		result.Message = fmt.Sprintf("Failed to activate: %v", err)
		result.Activation = activation
		return result, nil
	}

	result.Activation = activation
	if activation.Success {
		result.Success = true
		result.Message = "Program created and activated successfully"
	} else {
		result.Message = "Activation failed - check activation messages"
	}

	return result, nil
}

// maxSourceLineLength is the longest source line ADT accepts.
const maxSourceLineLength = 255

// longSourceLine returns the number (from 1) and length of the first line of
// source over maxSourceLineLength, or 0, 0. Trailing blanks do not count.
func longSourceLine(source string) (line, length int) {
	for i, text := range strings.Split(source, "\n") {
		if n := utf8.RuneCountInString(strings.TrimRight(text, " \t\r")); n > maxSourceLineLength {
			return i + 1, n
		}
	}
	return 0, 0
}

// CreateClassWithTestsResult represents the result of creating a class with unit tests.
type CreateClassWithTestsResult struct {
	Success        bool              `json:"success"`
	ClassName      string            `json:"className"`
	ObjectURL      string            `json:"objectUrl"`
	Activation     *ActivationResult `json:"activation,omitempty"`
	UnitTestResult *UnitTestResult   `json:"unitTestResult,omitempty"`
	Message        string            `json:"message,omitempty"`
}

// CreateClassWithTests creates a new class with unit tests and runs them.
// Workflow: CreateObject -> Lock -> UpdateSource -> CreateTestInclude -> UpdateClassInclude -> Unlock -> Activate -> RunUnitTests
func (c *Client) CreateClassWithTests(ctx context.Context, className string, description string, packageName string, classSource string, testSource string, transport string) (*CreateClassWithTestsResult, error) {
	className = strings.ToUpper(className)
	packageName = strings.ToUpper(packageName)

	// Unified mutation policy gate (op type + package + transport)
	if err := c.checkMutation(ctx, MutationContext{
		Op:        OpWorkflow,
		OpName:    "CreateClassWithTests",
		Package:   packageName,
		Transport: transport,
	}); err != nil {
		return nil, err
	}

	objectURL := fmt.Sprintf("/sap/bc/adt/oo/classes/%s", url.PathEscape(className))
	sourceURL := objectURL + "/source/main"

	result := &CreateClassWithTestsResult{
		ClassName: className,
		ObjectURL: objectURL,
	}
	var recovered bool
	defer func() {
		if recovered {
			result.Message += " — " + sourceReadBackWarning
		}
	}()

	// SAP refuses these on upload, by which time the class would exist.
	for _, in := range []struct{ name, source string }{
		{"class_source", classSource},
		{"test_source", testSource},
	} {
		if line, length := longSourceLine(in.source); line > 0 {
			result.Message = fmt.Sprintf("%s line %d is %d characters long; ABAP allows %d. Nothing was created.",
				in.name, line, length, maxSourceLineLength)
			return result, nil
		}
	}

	// Step 1: Create the class
	err := c.CreateObject(ctx, CreateObjectOptions{
		ObjectType:  ObjectTypeClass,
		Name:        className,
		Description: description,
		PackageName: packageName,
		Transport:   transport,
	})
	if err != nil {
		result.Message = fmt.Sprintf("Failed to create class: %v", err)
		return result, nil
	}

	// Same reasoning as CreateAndActivateProgram: packageName passed the gate
	// twice and the class was created there, so the three mutators that run
	// under the single lock below (UpdateSource, CreateTestInclude,
	// UpdateClassInclude — all of which resolve to this class URL) need not
	// each resolve the package again mid-window (issue #91).
	ctx = withMutationPackageChecked(ctx, objectURL)

	// From here on the class exists, so a failure has to say so. Deferred
	// before the lock release so it follows any advice about the lock.
	defer func() {
		if !result.Success {
			result.Message += fmt.Sprintf(" — class %[1]s was created and still exists, so do not create it again. "+
				`Fix the cause, then write the sources to it with SAP(action="edit", target="CLAS %[1]s", `+
				`params={"source": <class_source>, "test_source": <test_source>}) (WriteSource)`, className)
		}
	}()

	// Step 2: Lock
	lock, err := c.LockObject(ctx, objectURL, "MODIFY", transport)
	if err != nil {
		result.Message = fmt.Sprintf("Failed to lock object: %v", err)
		return result, nil
	}

	held := c.holdLock(objectURL, lock.LockHandle)
	defer held.releaseOnReturn(ctx, &result.Message)

	// Step 3: Update main source
	recovered, err = c.updateSourceWithReadBack(ctx, sourceURL, classSource, lock.LockHandle, transport)
	if err != nil {
		result.Message = fmt.Sprintf("Failed to update class source: %v", err)
		return result, nil
	}

	// Step 4: Create test include
	err = c.CreateTestInclude(ctx, className, lock.LockHandle, transport)
	if err != nil {
		result.Message = fmt.Sprintf("Failed to create test include: %v", err)
		return result, nil
	}

	// Step 5: Update test include
	err = c.UpdateClassInclude(ctx, className, ClassIncludeTestClasses, testSource, lock.LockHandle, transport)
	if err != nil {
		result.Message = fmt.Sprintf("Failed to update test source: %v", err)
		return result, nil
	}

	// Step 6: Unlock
	err = held.unlock(ctx)
	if err != nil {
		result.Message = fmt.Sprintf("Failed to unlock object: %v", err)
		return result, nil
	}

	// Step 7: Activate
	activation, err := c.Activate(ctx, objectURL, className)
	if err != nil {
		result.Message = fmt.Sprintf("Failed to activate: %v", err)
		result.Activation = activation
		return result, nil
	}
	result.Activation = activation

	if !activation.Success {
		result.Message = "Activation failed - check activation messages"
		return result, nil
	}

	// Step 8: Run unit tests
	flags := DefaultUnitTestFlags()
	testResult, err := c.RunUnitTests(ctx, objectURL, &flags)
	if err != nil {
		result.Message = fmt.Sprintf("Class activated but unit tests failed to run: %v", err)
		result.Success = true // Class was created successfully
		return result, nil
	}

	result.UnitTestResult = testResult
	result.Success = true
	result.Message = "Class created, activated, and unit tests executed successfully"

	return result, nil
}
