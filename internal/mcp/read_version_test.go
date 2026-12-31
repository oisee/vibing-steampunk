package mcp

import (
	"strings"
	"testing"
)

// A version that cannot be read must be an error: the active source in its
// place looks like the old one and is not.
func TestReadVersionNeverAnswersWithTheActiveSource(t *testing.T) {
	srv := serverForMode(t, "hyperfocused")
	for _, params := range []map[string]any{
		{"version": "00009"},
		{"version": float64(9)},
		{"version": "00009", "method": "RUN"},
	} {
		result, err := srv.handleUniversalTool(t.Context(), newRequest(map[string]any{
			"action": "read", "target": "CLAS ZCL_DEMO", "params": params,
		}))
		if err != nil {
			t.Fatal(err)
		}
		text := resultText(result)
		if !result.IsError || !(strings.Contains(text, "revisions") || strings.Contains(text, "version returns the whole")) {
			t.Errorf("%v did not go to the version history:\n%s", params, text)
		}
	}
}
