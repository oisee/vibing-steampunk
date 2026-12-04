package adt

import "testing"

// Warnings and infos do not stop a deploy; errors do.
func TestBlockingSyntaxErrors(t *testing.T) {
	in := []SyntaxCheckResult{
		{Line: 1, Severity: "W", Text: `Use the addition "USING CLIENT" instead of "CLIENT SPECIFIED".`},
		{Line: 2, Severity: "I", Text: "info"},
		{Line: 3, Severity: "E", Text: "Field X is unknown."},
		{Line: 4, Severity: "A", Text: "abort"},
		{Line: 5, Severity: "X", Text: "exception"},
	}
	got := blockingSyntaxErrors(in)
	if len(got) != 3 || got[0].Line != 3 || got[1].Line != 4 || got[2].Line != 5 {
		t.Fatalf("got %+v", got)
	}
	if blockingSyntaxErrors(in[:2]) != nil {
		t.Error("warnings alone block the deploy")
	}
}
