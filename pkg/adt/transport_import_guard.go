package adt

import (
	"fmt"
	"strings"
)

// vsp never runs a transport import. Adding a request to the import queue is
// allowed, and so is reading the queue; the import itself stays a human step
// in STMS. Every generic function-module entry point (rfc call, CallRFC over
// ZADT_VSP, the CLI, and extensions' Env.RFC) and every report/job entry
// point refuses the names below before any other check and before logon,
// whatever the safety configuration says.
//
// The lists are exact on purpose: a pattern such as "_IMPORT" would also
// refuse reading and filling the import queue, which the project allows.

// transportImportFMs start or schedule an import.
var transportImportFMs = map[string]bool{
	"CTS_API_IMPORT_CHANGE_REQUEST": true, // CTS API: import a request
	"TMS_MGR_IMPORT_TR_REQUEST":     true, // TMS: import requests (single, queue or schedule)
	"TMS_UI_IMPORT_TR_REQUEST":      true, // TMS UI wrapper of the same
	"TMS_TP_IMPORT":                 true, // tp IMPORT through TMS
	"TRINT_TP_INTERFACE":            true, // raw tp interface: runs any tp command, import included
}

// transportImportReports drive an import when they run: the import
// dispatcher, which applies imported objects (after-import methods, activation
// of the import buffer) in every client.
var transportImportReports = map[string]bool{
	"RDDIMPDP": true,
}

// IsTransportImportFM reports whether fm is on the transport-import denylist.
func IsTransportImportFM(fm string) bool {
	return transportImportFMs[strings.ToUpper(strings.TrimSpace(fm))]
}

// RefuseTransportImport returns an error for a function module on the
// transport-import denylist, and nil for any other.
func RefuseTransportImport(fm string) error {
	if IsTransportImportFM(fm) {
		return fmt.Errorf("function module %s imports a transport request: vsp never runs a transport import (import it in STMS)", strings.ToUpper(strings.TrimSpace(fm)))
	}
	return nil
}

// IsTransportImportReport reports whether a report drives a transport import:
// RDDIMPDP and its per-client variants RDDIMPDP_CLIENT_<nnn>.
func IsTransportImportReport(report string) bool {
	r := strings.ToUpper(strings.TrimSpace(report))
	return transportImportReports[r] || strings.HasPrefix(r, "RDDIMPDP_CLIENT_")
}

// RefuseTransportImportReport returns an error for a report that drives a
// transport import, and nil for any other.
func RefuseTransportImportReport(report string) error {
	if IsTransportImportReport(report) {
		return fmt.Errorf("report %s drives a transport import: vsp never runs a transport import (import it in STMS)", strings.ToUpper(strings.TrimSpace(report)))
	}
	return nil
}
