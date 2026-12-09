package mcp

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/oisee/vibing-steampunk/pkg/adt"
)

func TestQueryOutputFormat(t *testing.T) {
	var calls atomic.Int32
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/sap/bc/adt/core/discovery" {
			w.Header().Set("X-CSRF-Token", "test-token")
			return
		}
		calls.Add(1)
		_, _ = io.WriteString(w, `<tableData><columns><metadata name="ZCODE"/><dataSet><data>001</data><data>002</data></dataSet></columns><columns><metadata name="ATEXT"/><dataSet><data></data></dataSet></columns></tableData>`)
	}))
	defer backend.Close()
	server := NewServer(&Config{BaseURL: backend.URL, Username: "u", Password: "p", Client: "001"})
	expected := adt.TableContentsResult{
		Columns: []adt.TableColumn{{Name: "ZCODE"}, {Name: "ATEXT"}},
		Rows:    []map[string]any{{"ZCODE": "001", "ATEXT": ""}, {"ZCODE": "002"}},
	}
	defaultJSON, err := json.MarshalIndent(expected, "", "  ")
	if err != nil {
		t.Fatal(err)
	}

	for _, route := range []struct {
		name    string
		handler func(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error)
		args    map[string]any
	}{
		{"direct table", server.handleGetTableContents, kv("table_name", "T000")},
		{"direct SQL", server.handleRunQuery, kv("sql_query", "SELECT * FROM T000")},
		{"universal read", server.handleUniversalTool, kv("action", "read", "target", "TABL_CONTENTS T000")},
		{"universal preview", server.handleUniversalTool, kv("action", "query", "target", "TABL_CONTENTS T000")},
		{"universal SQL", server.handleUniversalTool, kv("action", "query", "target", "SELECT * FROM T000")},
		{"universal bare table", server.handleUniversalTool, kv("action", "query", "target", "T000")},
	} {
		t.Run(route.name, func(t *testing.T) {
			standard, err := route.handler(t.Context(), newRequest(route.args))
			if err != nil || standard.IsError || resultText(standard) != string(defaultJSON) {
				t.Fatalf("default response differed: %v, %v", standard, err)
			}
			args := copyParams(route.args)
			if _, universal := args["action"]; universal {
				args["params"] = kv("format", "compact")
			} else {
				args["format"] = "compact"
			}
			result, err := route.handler(t.Context(), newRequest(args))
			if err != nil || result.IsError {
				t.Fatalf("compact response: %v, %v", result, err)
			}
			text := resultText(result)
			if !strings.Contains(text, `"Rows":[["001",""],["002",null]]`) || len(text) >= len(defaultJSON) {
				t.Fatalf("unexpected compact response: %s", text)
			}
		})
	}

	before := calls.Load()
	invalid := kv("action", "query", "target", "TABL_CONTENTS T000", "params", kv("format", []any{"compact"}))
	result, err := server.handleUniversalTool(t.Context(), newRequest(invalid))
	if err != nil || !result.IsError || calls.Load() != before {
		t.Fatalf("invalid format should fail before ADT: %v, %v", result, err)
	}
}

func TestCompactQueryKeepsNotesAndEmptyRows(t *testing.T) {
	result, err := queryResult(&adt.TableContentsResult{Notes: []string{"SQL rewritten"}}, true)
	if err != nil || !strings.Contains(resultText(result), `"Rows":[],"Notes":["SQL rewritten"]`) {
		t.Fatalf("compact response: %v, %v", result, err)
	}
}
