package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestServiceKeyClient(t *testing.T) {
	for _, tc := range []struct{ name, abap, env, want string }{
		{"the key names it", `,"abap":{"sapClient":"200"}`, "", "200"},
		{"nobody names it", "", "", "100"},
		{"the environment wins", `,"abap":{"sapClient":"200"}`, "300", "300"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "key.json")
			key := `{"url":"https://sap.example.com","uaa":{"url":"https://uaa.example.com","clientid":"demo-client","clientsecret":"unused"}` + tc.abap + `}`
			if err := os.WriteFile(path, []byte(key), 0o600); err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{"SAP_URL", "SAP_USER", "SAP_PASSWORD", "SAP_PASS", "SAP_COOKIE_FILE", "SAP_COOKIE_STRING"} {
				t.Setenv(name, "")
			}
			t.Setenv("SAP_CLIENT", tc.env)
			t.Setenv("SAP_SERVICE_KEY", path)
			saved := *cfg
			t.Cleanup(func() { *cfg = saved })
			cfg.Username, cfg.Password, cfg.TransportCmd, cfg.Cookies = "", "", nil, nil

			resolveConfig(rootCmd)
			if _, err := readServiceKey(rootCmd); err != nil {
				t.Fatal(err)
			}
			if cfg.Client != tc.want || cfg.BaseURL != "https://sap.example.com" {
				t.Errorf("client %q at %q, want %q", cfg.Client, cfg.BaseURL, tc.want)
			}
		})
	}
}
