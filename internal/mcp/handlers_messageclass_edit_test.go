package mcp

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEditMSAGWritesMessages(t *testing.T) {
	var put string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-CSRF-Token", "token")
		switch {
		case r.Method == http.MethodPut:
			body, _ := io.ReadAll(r.Body)
			put = string(body)
		case r.URL.Query().Get("_action") == "LOCK":
			_, _ = io.WriteString(w, `<asx:abap xmlns:asx="http://www.sap.com/abapxml"><asx:values><DATA><LOCK_HANDLE>H1</LOCK_HANDLE></DATA></asx:values></asx:abap>`)
		case strings.Contains(r.URL.Path, "/messageclass/"):
			_, _ = io.WriteString(w, `<mc:messageClass xmlns:mc="http://www.sap.com/adt/MessageClass" xmlns:adtcore="http://www.sap.com/adt/core" adtcore:name="ZDEMO" adtcore:description="Demo"/>`)
		}
	}))
	defer srv.Close()
	s := NewServer(&Config{BaseURL: srv.URL, Client: "100", Language: "DE", Username: "TESTUSER", Password: "unused", Mode: "hyperfocused"})

	res, handled, err := s.routeSourceAction(context.Background(), "edit", "MSAG", "ZDEMO", map[string]any{"messages": map[string]any{"009": "A & B"}})
	if err != nil || !handled || res.IsError {
		t.Fatalf("handled=%v err=%v res=%+v", handled, err, res)
	}
	if !strings.Contains(put, `mc:msgno="009" mc:msgtext="A &amp; B"`) || !strings.Contains(put, `adtcore:language="DE"`) {
		t.Errorf("PUT body: %s", put)
	}

	put = ""
	res, handled, _ = s.routeSourceAction(context.Background(), "edit", "MSAG", "ZDEMO", map[string]any{"source": "x"})
	if !handled || !res.IsError || put != "" {
		t.Errorf("source instead of messages: handled=%v isError=%v put=%q", handled, res.IsError, put)
	}
}
