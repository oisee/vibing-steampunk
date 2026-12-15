package mcp

import "testing"

func TestGctsToolRegistration(t *testing.T) {
	names := []string{
		"GctsListRepositories",
		"GctsGetRepository",
		"GctsCreateRepository",
		"GctsDeleteRepository",
		"GctsCloneRepository",
		"GctsPull",
		"GctsCommit",
		"GctsListBranches",
		"GctsSwitchBranch",
		"GctsGetHistory",
	}

	for _, tc := range []struct {
		mode     string
		disabled string
		want     bool
	}{
		{"expert", "", true},
		{"expert", "GC", false},
		{"expert", "gc", false},
		{"expert", "5THDGC", false},
		{"expert", "G", true},
		{"expert", "C", true},
		{"focused", "", false},
		{"hyperfocused", "", false},
	} {
		t.Run(tc.mode+"/"+tc.disabled, func(t *testing.T) {
			s := NewServer(&Config{
				BaseURL:        "https://example.invalid",
				Username:       "tester",
				Password:       "unused",
				Client:         "000",
				Language:       "EN",
				Mode:           tc.mode,
				DisabledGroups: tc.disabled,
			})
			registered := s.mcpServer.ListTools()
			for _, name := range names {
				_, got := registered[name]
				if got != tc.want {
					t.Errorf("%s registered=%v, want %v",
						name, got, tc.want)
				}
			}
			if tc.mode == "expert" && tc.disabled == "GC" {
				for _, name := range []string{"GitTypes", "ListTransports"} {
					if _, ok := registered[name]; !ok {
						t.Errorf("GC unexpectedly disabled %s", name)
					}
				}
			}
		})
	}
}
