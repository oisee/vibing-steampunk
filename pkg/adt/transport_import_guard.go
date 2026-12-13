package adt

import (
	"fmt"
	"strings"
)

// vsp never runs a transport import. Adding a request to the import queue is
// allowed; the import itself stays a human step in STMS. Every generic
// function-module entry point (rfc call, CallRFC over ZADT_VSP, the CLI, and
// extensions' Env.RFC) refuses these names before any other check and before
// anything is sent, whatever the safety configuration says.
var transportImportFMs = map[string]bool{
	"CTS_API_IMPORT_CHANGE_REQUEST": true,
	"TMS_MGR_IMPORT_TR_REQUEST":     true,
	"TMS_TP_IMPORT":                 true,
}

// IsTransportImportFM reports whether a function module name is on the
// transport-import denylist: the named modules, and any CTS_ or TMS_ module
// whose name contains _IMPORT. The match is deliberately broad; a refused
// read of an import queue is the price of never starting an import.
func IsTransportImportFM(fm string) bool {
	fm = strings.ToUpper(strings.TrimSpace(fm))
	if transportImportFMs[fm] {
		return true
	}
	return (strings.HasPrefix(fm, "CTS_") || strings.HasPrefix(fm, "TMS_")) && strings.Contains(fm, "_IMPORT")
}

// RefuseTransportImport returns an error for a function module on the
// transport-import denylist, and nil for any other.
func RefuseTransportImport(fm string) error {
	if IsTransportImportFM(fm) {
		return fmt.Errorf("function module %s imports a transport request: vsp never runs a transport import (import it in STMS)", strings.ToUpper(strings.TrimSpace(fm)))
	}
	return nil
}
