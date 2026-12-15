package adt

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// GetSpoolOutput hands back the spool text without the list format escapes
// RSTS_READ leaves in it.
func TestGetSpoolOutputStripsFormatEscapes(t *testing.T) {
	up := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		_ = c.WriteJSON(map[string]any{"id": "welcome", "success": true, "data": map[string]any{"session": "S1"}})
		for {
			var req map[string]any
			if err := c.ReadJSON(&req); err != nil {
				return
			}
			_ = c.WriteJSON(map[string]any{"id": req["id"], "success": true, "data": map[string]any{
				"spool_id": "27200", "lines": 2,
				"output": "\uf8ffCOL4H\uf8fc│\uf8ffCOL0HCOL_BACKGROUND\uf8ffCOL4H\uf8fc│  \nplain",
			}})
		}
	}))
	defer srv.Close()

	c := NewAMDPWebSocketClient(srv.URL, "100", "TESTUSER", "unused", true)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := c.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	res, err := c.GetSpoolOutput(ctx, "27200")
	if err != nil {
		t.Fatal(err)
	}
	if want := "│COL_BACKGROUND│  \nplain"; res.Output != want {
		t.Fatalf("output %q, want %q", res.Output, want)
	}
}
