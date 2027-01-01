package adt

import (
	"context"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
)

// Without a transport the texts go to the request the class is locked in, and
// only when transportable edits are allowed.
func TestWriteMessageClassTexts_UsesTheRequestOfTheLock(t *testing.T) {
	for name, tc := range map[string]struct {
		opts []Option
		want []string
	}{
		"allowed": {[]Option{WithAllowTransportableEdits()}, []string{"LOCK", "PUT TR-EXAMPLE", "UNLOCK"}},
		"refused": {nil, []string{"LOCK", "UNLOCK"}},
	} {
		t.Run(name, func(t *testing.T) {
			var steps []string
			client := newStubbedClient(t, &adtRecorder{}, func(w http.ResponseWriter, r *http.Request) {
				if !strings.Contains(r.URL.Path, "/messageclass/") {
					return
				}
				switch r.Method {
				case http.MethodGet:
					_, _ = io.WriteString(w, `<mc:messageClass xmlns:mc="http://www.sap.com/adt/MessageClass" xmlns:adtcore="http://www.sap.com/adt/core" adtcore:name="ZDEMO_MC" adtcore:description="demo" adtcore:masterLanguage="EN"><adtcore:packageRef adtcore:name="ZDEMO"/></mc:messageClass>`)
				case http.MethodPut:
					steps = append(steps, "PUT "+r.URL.Query().Get("corrNr"))
				default:
					action := r.URL.Query().Get("_action")
					steps = append(steps, action)
					if action == "LOCK" {
						w.Header().Set("Content-Type", "application/vnd.sap.as+xml")
						_, _ = io.WriteString(w, `<asx:abap xmlns:asx="http://www.sap.com/abapxml"><asx:values><DATA><LOCK_HANDLE>HANDLE-1</LOCK_HANDLE><CORRNR>TR-EXAMPLE</CORRNR></DATA></asx:values></asx:abap>`)
					}
				}
			}, tc.opts...)
			err := client.WriteMessageClassTexts(context.Background(), "ZDEMO_MC", "EN", []MessageClassMessage{{Number: "001", Text: "Hello"}}, "", "")
			if (err == nil) != (tc.opts != nil) {
				t.Errorf("err = %v", err)
			}
			if !slices.Equal(steps, tc.want) {
				t.Errorf("steps %q, want %q", steps, tc.want)
			}
		})
	}
}
