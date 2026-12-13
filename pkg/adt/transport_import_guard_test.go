package adt

import (
	"context"
	"strings"
	"testing"
)

func TestTransportImportDenylist(t *testing.T) {
	for _, fm := range []string{"CTS_API_IMPORT_CHANGE_REQUEST", "TMS_MGR_IMPORT_TR_REQUEST", "TMS_TP_IMPORT", " tms_tp_import ", "TMS_OTHER_IMPORT_X", "CTS_X_IMPORT"} {
		if err := RefuseTransportImport(fm); err == nil || !strings.Contains(err.Error(), "never runs a transport import") {
			t.Errorf("%q: %v", fm, err)
		}
	}
	for _, fm := range []string{"RFC_PING", "TR_APPEND_TO_COMM_OBJS_KEYS", "ZVSP_GIT_IMPORT", "BAPI_IMPORT_X", "TMS_MGR_FORWARD_TR_REQUEST"} {
		if err := RefuseTransportImport(fm); err != nil {
			t.Errorf("%q refused: %v", fm, err)
		}
	}
}

func TestWebSocketCallRFCRefusesTransportImportBeforeConnecting(t *testing.T) {
	// A client that was never connected: the refusal must come first, not
	// "not connected".
	c := &DebugWebSocketClient{}
	_, err := c.CallRFC(context.Background(), "TMS_TP_IMPORT", nil)
	if err == nil || !strings.Contains(err.Error(), "never runs a transport import") {
		t.Fatalf("CallRFC TMS_TP_IMPORT: %v", err)
	}
}
