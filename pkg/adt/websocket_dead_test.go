package adt

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// The peer takes requests and answers only the one named "alive", with the
// socket open all the time: what an ended APC session looks like (#276).
func TestWebSocketTimeoutMarksTheConnectionDead(t *testing.T) {
	up := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		_ = c.WriteJSON(map[string]any{"id": "welcome", "success": true})
		for {
			var req map[string]any
			if err := c.ReadJSON(&req); err != nil {
				return
			}
			if req["action"] == "alive" {
				_ = c.WriteJSON(map[string]any{"id": req["id"], "success": true})
			}
		}
	}))
	defer srv.Close()

	c := NewBaseWebSocketClient(srv.URL, "100", "TESTUSER", "unused", true)
	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	if _, err := c.SendDomainRequest(context.Background(), "report", "lost", nil, 50*time.Millisecond); err == nil {
		t.Fatal("want a timeout")
	}
	if c.IsConnected() {
		t.Error("a connection that let a request time out still counts as connected")
	}
	// Any later message proves the session alive again.
	if _, err := c.SendDomainRequest(context.Background(), "report", "alive", nil, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	if !c.IsConnected() {
		t.Error("an answered request did not clear the mark")
	}
}
