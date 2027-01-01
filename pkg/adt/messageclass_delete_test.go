package adt

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
)

const deleteMessagesClassXML = `<mc:messageClass xmlns:mc="http://www.sap.com/adt/MessageClass" xmlns:adtcore="http://www.sap.com/adt/core" adtcore:name="ZDEMO_MC" adtcore:description="Demo" adtcore:language="EN" adtcore:masterLanguage="EN"><adtcore:packageRef adtcore:name="$TMP"/><mc:messages mc:msgno="001" mc:msgtext="Keep" mc:selfexplainatory="true"/><mc:messages mc:msgno="009" mc:msgtext="A &amp; B" mc:selfexplainatory="true"/></mc:messageClass>`

func TestDeleteMessages(t *testing.T) {
	for _, tc := range []struct {
		name      string
		putStatus int
		wantErr   bool
	}{{"deleted", 200, false}, {"refused PUT still releases both locks", 500, true}} {
		t.Run(tc.name, func(t *testing.T) {
			var steps []string
			var put, unlockAll string
			client := newStubbedClient(t, &adtRecorder{}, func(w http.ResponseWriter, r *http.Request) {
				if !strings.Contains(r.URL.Path, "/messageclass/") {
					return
				}
				body, _ := io.ReadAll(r.Body)
				action := r.URL.Query().Get("_action")
				steps = append(steps, strings.TrimSpace(r.Method+" "+action))
				switch {
				case r.Method == http.MethodGet:
					_, _ = io.WriteString(w, deleteMessagesClassXML)
				case action == "LOCK_MSG":
					_, _ = io.WriteString(w, `<asx:abap xmlns:asx="http://www.sap.com/abapxml"><asx:values><DATA><LOCK_HANDLE>MSG_LOCK</LOCK_HANDLE></DATA></asx:values></asx:abap>`)
				case action == "LOCK":
					if q := r.URL.Query(); q.Get("msgNo") != "009" || q.Get("onSave") != "X" {
						t.Errorf("class lock query %v", q)
					}
					_, _ = io.WriteString(w, `<asx:abap xmlns:asx="http://www.sap.com/abapxml"><asx:values><DATA><LOCK_HANDLE>CLASS_LOCK</LOCK_HANDLE></DATA></asx:values></asx:abap>`)
				case action == "UNLOCK_ALL":
					unlockAll = r.URL.Path + " " + string(body)
				case r.Method == http.MethodPut:
					put = r.URL.Query().Get("lockHandle") + " " + string(body)
					w.WriteHeader(tc.putStatus)
				}
			})

			err := client.DeleteMessages(context.Background(), "zdemo_mc", []string{"009"}, "")
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, want error %v", err, tc.wantErr)
			}
			if want := []string{"GET", "POST LOCK_MSG", "POST LOCK", "PUT", "POST UNLOCK", "POST UNLOCK_ALL"}; !slices.Equal(steps, want) {
				t.Errorf("requests %q, want %q", steps, want)
			}
			if !strings.HasPrefix(put, "CLASS_LOCK ") ||
				!strings.Contains(put, `<mc:deletedmessages mc:msgno="009" mc:msgtext="A &amp; B" mc:selfexplainatory="true" mc:lockhandle="MSG_LOCK">`) ||
				strings.Contains(put, "<mc:messages") {
				t.Errorf("PUT %s", put)
			}
			if want := "/sap/bc/adt/messageclass/zdemo_mc/messages/009 [009]"; unlockAll != want {
				t.Errorf("UNLOCK_ALL %q, want %q", unlockAll, want)
			}
		})
	}
}

func TestDeleteMessages_UnknownNumberLocksNothing(t *testing.T) {
	client := newStubbedClient(t, &adtRecorder{}, func(w http.ResponseWriter, r *http.Request) {
		if a := r.URL.Query().Get("_action"); a != "" || r.Method == http.MethodPut {
			t.Errorf("unexpected %s %s", r.Method, a)
		}
		_, _ = fmt.Fprint(w, deleteMessagesClassXML)
	})
	if err := client.DeleteMessages(context.Background(), "ZDEMO_MC", []string{"010"}, ""); err == nil {
		t.Fatal("want an error for a number the class does not have")
	}
}

// Without a transport the PUT goes under the request the class is locked in,
// and only when transportable edits are allowed.
func TestDeleteMessages_UsesTheRequestOfTheLock(t *testing.T) {
	for _, tc := range []struct {
		name string
		opts []Option
		want []string
	}{
		{"allowed", []Option{WithAllowTransportableEdits()}, []string{"PUT TR-EXAMPLE", "UNLOCK", "UNLOCK_ALL"}},
		{"refused", nil, []string{"UNLOCK", "UNLOCK_ALL"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var steps []string
			client := newStubbedClient(t, &adtRecorder{}, func(w http.ResponseWriter, r *http.Request) {
				action := r.URL.Query().Get("_action")
				switch {
				case !strings.Contains(r.URL.Path, "/messageclass/"):
				case r.Method == http.MethodGet:
					_, _ = io.WriteString(w, deleteMessagesClassXML)
				case r.Method == http.MethodPut:
					steps = append(steps, "PUT "+r.URL.Query().Get("corrNr"))
				case strings.HasPrefix(action, "UNLOCK"):
					steps = append(steps, action)
				default:
					_, _ = io.WriteString(w, `<asx:abap xmlns:asx="http://www.sap.com/abapxml"><asx:values><DATA><LOCK_HANDLE>H_`+action+`</LOCK_HANDLE><CORRNR>TR-EXAMPLE</CORRNR></DATA></asx:values></asx:abap>`)
				}
			}, tc.opts...)
			err := client.DeleteMessages(context.Background(), "ZDEMO_MC", []string{"009"}, "")
			if (err == nil) != (tc.opts != nil) {
				t.Errorf("err = %v", err)
			}
			if !slices.Equal(steps, tc.want) {
				t.Errorf("steps %q, want %q", steps, tc.want)
			}
		})
	}
}
