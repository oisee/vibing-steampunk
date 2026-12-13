package adt

import (
	"context"
	"strings"
	"testing"
)

func TestTransportImportDenylist(t *testing.T) {
	for _, fm := range []string{"CTS_API_IMPORT_CHANGE_REQUEST", "TMS_MGR_IMPORT_TR_REQUEST", "TMS_UI_IMPORT_TR_REQUEST", "TMS_TP_IMPORT", " tms_tp_import ", "TRINT_TP_INTERFACE"} {
		if err := RefuseTransportImport(fm); err == nil || !strings.Contains(err.Error(), "never runs a transport import") {
			t.Errorf("%q: %v", fm, err)
		}
	}
	// Reading the import queue and adding a request to it stay allowed: the
	// project rule forbids only the import itself.
	for _, fm := range []string{
		"TMS_MGR_READ_IMPORT_QUEUE", "TMS_MGR_REFRESH_IMPORT_QUEUES", "TMS_UI_SHOW_IMPORT_QUEUE", // read the queue
		"TMS_MGR_FORWARD_TR_REQUEST", "TMS_UI_APPEND_TR_REQUEST", // add a request to the queue
		"RFC_PING", "TR_APPEND_TO_COMM_OBJS_KEYS", "ZVSP_GIT_IMPORT", "CTS_X_IMPORT",
	} {
		if err := RefuseTransportImport(fm); err != nil {
			t.Errorf("%q refused: %v", fm, err)
		}
	}
}

func TestTransportImportReportDenylist(t *testing.T) {
	for _, r := range []string{"RDDIMPDP", "rddimpdp", "RDDIMPDP_CLIENT_000", "RDDIMPDP_CLIENT_100"} {
		if err := RefuseTransportImportReport(r); err == nil || !strings.Contains(err.Error(), "never runs a transport import") {
			t.Errorf("%q: %v", r, err)
		}
	}
	for _, r := range []string{"ZDEMO_REPORT", "RSPARAM", "RDDIMPDPX"} {
		if err := RefuseTransportImportReport(r); err != nil {
			t.Errorf("%q refused: %v", r, err)
		}
	}
}

func TestWebSocketCallsRefuseTransportImportBeforeConnecting(t *testing.T) {
	// Clients that were never connected: the refusal must come first, not
	// "not connected".
	c := &DebugWebSocketClient{}
	if _, err := c.CallRFC(context.Background(), "TMS_TP_IMPORT", nil); err == nil || !strings.Contains(err.Error(), "never runs a transport import") {
		t.Errorf("CallRFC TMS_TP_IMPORT: %v", err)
	}
	if err := c.RunReport(context.Background(), "RDDIMPDP", ""); err == nil || !strings.Contains(err.Error(), "never runs a transport import") {
		t.Errorf("RunReport RDDIMPDP: %v", err)
	}
	if _, err := c.RunReportSync(context.Background(), "RDDIMPDP_CLIENT_000", ""); err == nil || !strings.Contains(err.Error(), "never runs a transport import") {
		t.Errorf("RunReportSync RDDIMPDP_CLIENT_000: %v", err)
	}
	a := &AMDPWebSocketClient{}
	if _, err := a.RunReport(context.Background(), RunReportParams{Report: "RDDIMPDP"}); err == nil || !strings.Contains(err.Error(), "never runs a transport import") {
		t.Errorf("AMDP RunReport RDDIMPDP: %v", err)
	}
}
