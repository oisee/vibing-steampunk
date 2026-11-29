// Package mcp provides the MCP server implementation for ABAP ADT tools.
// tools_focused.go defines the focused mode tool whitelist.
package mcp

// focusedToolSet returns the set of tools enabled in focused mode (81+ essential tools).
func focusedToolSet() map[string]bool {
	return map[string]bool{
		// The universal router. It is on the whitelist rather than special-cased
		// so that focused mode reaches the analyze surface — thirty-eight types
		// that are routed through SAP() and registered as tools nowhere — and so
		// that a deployment can still switch it off by name like anything else.
		"SAP": true,

		// Unified tools (2)
		"GetSource":   true,
		"WriteSource": true,

		// Search tools (3) - foundation
		"GrepObjects":  true, // Multi-object search (replaces GrepObject)
		"GrepPackages": true, // Multi-package + recursive (replaces GrepPackage)
		"SearchObject": true,

		// Primary workflow (1)
		"EditSource": true,

		// Data/Metadata read (6)
		"GetTable":             true,
		"GetTableContents":     true,
		"RunQuery":             true,
		"GetPackage":           true, // Metadata: package contents
		"GetFunctionGroup":     true, // Metadata: function module list
		"GetCDSDependencies":   true, // CDS dependency tree
		"GetCDSImpactAnalysis": true, // CDS reverse dependencies (where-used)
		"GetCDSElementInfo":    true, // CDS element/field metadata
		"GetMessages":          true, // Message class texts (SE91)

		// Clean Core / API Release State (1)
		"GetAPIReleaseState": true, // S/4HANA Cloud compatibility check

		// Code intelligence (3)
		"FindDefinition": true,
		"FindReferences": true,
		"GetContext":     true, // Dependency context compression

		// Development tools (11)
		"SyntaxCheck":        true,
		"RunUnitTests":       true,
		"RunATCCheck":        true, // Code quality checks
		"Activate":           true, // Re-activate objects without editing
		"ActivatePackage":    true, // Batch activation of all inactive objects
		"PrettyPrint":        true, // Format ABAP code
		"GetInactiveObjects": true, // List pending activations
		"CreatePackage":      true, // Create local packages ($...)
		"CreateTable":        true, // Create DDIC tables from JSON
		"CompareSource":      true, // Diff two objects
		"CloneObject":        true, // Copy object to new name
		"GetClassInfo":       true, // Quick class metadata

		// LockObject and UnlockObject used to sit here, and focused mode had
		// nothing that accepts a lock handle — no UpdateSource, no
		// DeleteObject, no include writers. So an agent in this mode could
		// take a lock and had no way to spend it: the only reachable outcome
		// was a stranded ENQUEUE somebody clears by hand in SM12. Writing is
		// covered by WriteSource and EditSource, which lock internally (#169).

		// File-based operations (2)
		"ImportFromFile": true, // File → SAP (replaces DeployFromFile)
		"ExportToFile":   true, // SAP → File (replaces SaveToFile)

		// System information (2)
		"GetSystemInfo":          true, // System ID, release, kernel
		"GetInstalledComponents": true, // Installed software components

		// Code analysis (7)
		"GetCallGraph":       true, // Call hierarchy for methods/functions
		"GetObjectStructure": true, // Object explorer tree
		"GetCallersOf":       true, // Simplified up traversal
		"GetCalleesOf":       true, // Simplified down traversal
		"AnalyzeCallGraph":   true, // Call graph statistics
		"CompareCallGraphs":  true, // Compare static vs actual execution
		"TraceExecution":     true, // Composite RCA tool
		"CheckBoundaries":    true, // Package boundary violation analysis
		"AnalyzeABAPCode":    true, // Native Go code analysis (abaplint v2)

		// Runtime errors / Short dumps (2)
		"ListDumps": true, // List runtime errors (consistent with List* pattern)
		"GetDump":   true, // Get dump details

		// ABAP Profiler / Traces (2)
		"ListTraces": true, // List trace files
		"GetTrace":   true, // Get trace analysis

		// SQL Trace / ST05 (2)
		"GetSQLTraceState": true, // Check if SQL trace is active
		"ListSQLTraces":    true, // List SQL trace files

		// External Breakpoints via WebSocket (ZADT_VSP)
		// REST API returns 403 CSRF, but WebSocket works perfectly
		"SetBreakpoint":    true, // Set line breakpoint
		"GetBreakpoints":   true, // List active breakpoints
		"DeleteBreakpoint": true, // Remove breakpoint
		"CallRFC":          true, // Call function module via WebSocket (trigger execution)
		"MoveObject":       true, // Move object to different package

		// Dynamic Logpoints (4) - plain ADT /dlp resources, no ZADT_VSP needed
		"ListLogpoints":   true, // List dynamic logpoints
		"SetLogpoint":     true, // Create a dynamic logpoint (no code change, no transport)
		"DeleteLogpoint":  true, // Delete a dynamic logpoint or reset its results
		"GetLogpointLogs": true, // Read recorded log keys and field values

		// Debugger Session (6)
		"DebuggerListen":       true, // Wait for debuggee to hit breakpoint
		"DebuggerAttach":       true, // Attach to debuggee
		"DebuggerDetach":       true, // Detach from debug session
		"DebuggerStep":         true, // Step through code
		"DebuggerGetStack":     true, // Get call stack
		"DebuggerGetVariables": true, // Get variable values

		// UI5/Fiori BSP Management (3 read-only - ADT filestore is read-only)
		"UI5ListApps":       true, // List UI5 applications
		"UI5GetApp":         true, // Get UI5 app details
		"UI5GetFileContent": true, // Get file content from UI5 app

		// AMDP (HANA) Debugger - expert mode only
		"AMDPDebuggerStart":  true,
		"AMDPDebuggerResume": true,
		"AMDPDebuggerStop":   true,
		"AMDPDebuggerStep":   true,
		"AMDPGetVariables":   true,
		"AMDPSetBreakpoint":  true,
		"AMDPGetBreakpoints": true,

		// Version History (3)
		"GetRevisions":      true, // List object version history
		"GetRevisionSource": true, // Get source of a specific version
		"CompareVersions":   true, // Compare two versions with diff

		// Testing & Quality (2)
		"GetCodeCoverage":    true, // Run tests with line-level coverage
		"GetCheckRunResults": true, // Detailed check run findings

		// CTS/Transport Management (2 read-only in focused mode)
		"ListTransports": true, // List transport requests
		"GetTransport":   true, // Get transport details with objects

		// gCTS is deliberately absent. Its tools name nothing: registerGCTSTools
		// is never called, so the four entries that used to sit here whitelisted
		// tools that no mode registers — which reads as a capability that is
		// present and switched off, rather than one that was never wired up.
		// The handlers still exist (internal/mcp/handlers_gcts.go, pkg/adt/gcts.go);
		// connecting or deleting them is an open decision, see agenda/AGENDA.md.

		// Git/abapGit Integration (via ZADT_VSP WebSocket)
		"GitTypes":  true, // List 158 supported object types
		"GitExport": true, // Export packages/objects to abapGit ZIP

		// Report Execution (via ZADT_VSP WebSocket)
		"RunReport":       true, // Execute reports with params/variants, capture ALV
		"RunReportAsync":  true, // Background report execution with polling
		"GetAsyncResult":  true, // Retrieve async task results
		"GetVariants":     true, // List report variants
		"GetTextElements": true, // Get program text elements
		"SetTextElements": true, // Set program text elements

		// Install/Setup tools
		"InstallZADTVSP":   true, // Deploy ZADT_VSP WebSocket handler to SAP
		"ListDependencies": true, // List available dependencies for installation
		"DeployZip":        true, // Deploy objects from abapGit-format ZIP to SAP package

		// i18n/Translation tools (read-only in focused mode)
		"GetObjectTextsInLanguage": true, // Get object source in specific language
		"GetDataElementLabels":     true, // Get data element labels in specific language
		"GetMessageClassTexts":     true, // Get message class texts in specific language
		"GetTextPool":              true, // Get text pool entries in specific language
		"CompareLanguages":         true, // Compare object texts between two languages
	}
}
