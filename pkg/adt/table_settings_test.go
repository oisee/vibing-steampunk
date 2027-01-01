package adt

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

const settingsSample = `<ts:tableSettings xmlns:ts="http://www.sap.com/dictionary/table/settings" xmlns:adtcore="http://www.sap.com/adt/core" adtcore:name="ZDEMO_TAB" adtcore:type="TABL/DTT" adtcore:description="A &amp; B">
<ts:dataClassCategory>APPL1</ts:dataClassCategory><ts:sizeCategory>0</ts:sizeCategory>
<ts:buffering><ts:allowed>N</ts:allowed><ts:type/><ts:areaKeyFields>0</ts:areaKeyFields></ts:buffering>
<ts:storageType>C</ts:storageType><ts:sharingType/><ts:loadUnit/>
<ts:translation ts:value="" ts:isVisible="false" ts:isEditable="false" ts:granularity="2"/>
<ts:loggingEnabled>false</ts:loggingEnabled><ts:supportsLoggingAssessment>false</ts:supportsLoggingAssessment><ts:isWritableByAMDP>false</ts:isWritableByAMDP></ts:tableSettings>`

func TestTableSettings(t *testing.T) {
	ctx := context.Background()
	for _, fail := range []bool{false, true} {
		rec := &adtRecorder{}
		c := newStubbedClient(t, rec, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/sap/bc/adt/ddic/db/settings/zdemo_tab" {
				t.Errorf("path %s", r.URL.Path)
			}
			q := r.URL.Query()
			switch {
			case r.Method == "GET":
				if r.Header.Get("Accept") != tableSettingsMedia {
					t.Error("wrong media type")
				}
				w.Header().Set("ETag", `"1"`)
				_, _ = io.WriteString(w, settingsSample)
			case q.Get("_action") == "LOCK":
				_, _ = io.WriteString(w, testLockXML)
			case r.Method == "PUT":
				body, _ := io.ReadAll(r.Body)
				if r.Header.Get("If-Match") != `"1"` || r.Header.Get("Content-Type") != tableSettingsMedia || q.Get("lockHandle") != "HANDLE-1" {
					t.Errorf("invalid PUT %s", r.URL)
				}
				for _, part := range []string{`adtcore:description="A &amp; B"`, "<ts:sizeCategory>1</ts:sizeCategory>", "<ts:allowed>N</ts:allowed>", "<ts:isWritableByAMDP>false</ts:isWritableByAMDP>", "<ts:loggingEnabled>true</ts:loggingEnabled>"} {
					if !strings.Contains(string(body), part) {
						t.Errorf("missing %s: %s", part, body)
					}
				}
				if fail {
					w.WriteHeader(http.StatusPreconditionFailed)
				}
			case q.Get("_action") == "UNLOCK":
				if q.Get("lockHandle") != "HANDLE-1" {
					t.Error("wrong unlock handle")
				}
			default:
				t.Errorf("unexpected %s %s", r.Method, r.URL)
			}
		})
		got, err := c.GetTableSettings(ctx, "ZDEMO_TAB")
		if err != nil || got.DataClass != "APPL1" || got.Size != "0" || got.Buffering.Allowed != "N" {
			t.Fatalf("settings %+v %v", got, err)
		}
		err = c.UpdateTableSettings(ctx, "ZDEMO_TAB", map[string]any{"sizeCategory": "1", "loggingEnabled": true}, "")
		if (err != nil) != fail {
			t.Fatalf("update failure=%t: %v", fail, err)
		}
		calls := rec.snapshot()
		if len(calls) != 5 || !isLock(calls[1]) || calls[2].query.Get("version") != "inactive" || calls[3].method != "PUT" || calls[4].query.Get("_action") != "UNLOCK" {
			t.Fatalf("trace: %v", calls)
		}
		assertWindowStateful(t, calls, 1, 4)
	}
}

func TestTableSettingsBlocked(t *testing.T) {
	c := newStubbedClient(t, &adtRecorder{}, func(http.ResponseWriter, *http.Request) { t.Error("unexpected request") }, WithSafety(SafetyConfig{ReadOnly: true, DisallowedOps: "R"}))
	if _, err := c.GetTableSettings(context.Background(), "ZDEMO_TAB"); err == nil {
		t.Error("read allowed")
	}
	if err := c.UpdateTableSettings(context.Background(), "ZDEMO_TAB", map[string]any{"loggingEnabled": true}, ""); err == nil || !strings.Contains(err.Error(), "UpdateTableSettings") {
		t.Errorf("update: %v", err)
	}
}
