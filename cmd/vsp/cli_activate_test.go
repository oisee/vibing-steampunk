package main

import (
	"strings"
	"testing"
)

func TestSourceActivateReadOnlyFlag(t *testing.T) {
	t.Setenv("SAP_URL", "https://dev.example.local")
	t.Setenv("SAP_USER", "TESTUSER")
	t.Setenv("SAP_PASSWORD", "test")
	previous := cfg.ReadOnly
	defer func() { cfg.ReadOnly = previous; rootCmd.SetArgs(nil) }()
	rootCmd.SetArgs([]string{"--read-only", "source", "activate", "CLAS", "ZCL_DEMO"})
	err := rootCmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Fatalf("source activate under --read-only: %v", err)
	}
}
