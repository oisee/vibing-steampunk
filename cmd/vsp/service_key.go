package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/oisee/vibing-steampunk/pkg/adt"
)

// serviceKeyPath is the service key file: --service-key, else SAP_SERVICE_KEY.
func serviceKeyPath(cmd *cobra.Command) string {
	if path, _ := cmd.Flags().GetString("service-key"); path != "" {
		return path
	}
	return viper.GetString("SERVICE_KEY")
}

// readServiceKey loads the service key, if one is named, and takes the URL
// and, unless one is set, the client from it.
func readServiceKey(cmd *cobra.Command) (*adt.ServiceKey, error) {
	path := serviceKeyPath(cmd)
	if path == "" {
		return nil, nil
	}
	flagged := func(names ...string) bool {
		for _, n := range names {
			if v, _ := cmd.Flags().GetString(n); v != "" || viper.GetString(strings.ReplaceAll(n, "-", "_")) != "" {
				return true
			}
		}
		return false
	}
	if cfg.Username != "" || cfg.Password != "" || len(cfg.TransportCmd) > 0 || flagged("cookie-file", "cookie-string") || otherInteractiveLogon(cmd) {
		return nil, errors.New("--service-key is a logon of its own; remove the other authentication options")
	}
	key, err := adt.ReadServiceKey(path)
	if err != nil {
		return nil, err
	}
	cfg.BaseURL = key.URL
	// IsSet, unlike GetString, does not count the default of --client.
	if !cmd.Flags().Changed("client") && !viper.IsSet("client") {
		cfg.Client = cmp.Or(key.ABAP.SAPClient, "100") // 100: the client SAP delivers BTP ABAP systems with
	}
	return key, nil
}

// loginWithServiceKey signs the user in before the server starts, so that no
// tool call has to wait for a person.
func loginWithServiceKey(ctx context.Context, key *adt.ServiceKey) error {
	logon := &adt.ServiceKeyLogon{Key: key, Open: openLogonPage}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if _, err := logon.Token(ctx); err != nil {
		return err
	}
	cfg.BearerToken = logon.Token
	return nil
}

// openLogonPage prints the page as well: the server may run where no browser is.
func openLogonPage(page string) error {
	fmt.Fprintf(os.Stderr, "[vsp] Sign in to SAP BTP in the browser: %s\n", page)
	name, args := "xdg-open", []string{page}
	switch runtime.GOOS {
	case "darwin":
		name = "open"
	case "windows":
		// Not "cmd /c start", which cuts the URL at its first &.
		name, args = "rundll32", []string{"url.dll,FileProtocolHandler", page}
	}
	open := exec.Command(name, args...)
	if err := open.Start(); err != nil {
		fmt.Fprintf(os.Stderr, "[vsp] No browser could be started (%v); open the page yourself\n", err)
		return nil
	}
	go func() { _ = open.Wait() }()
	return nil
}
