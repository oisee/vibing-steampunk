package main

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/oisee/vibing-steampunk/pkg/adt"
	"github.com/spf13/cobra"
)

// Activation lives under source because it completes a source write that SAP
// saved but did not activate, using the same TYPE NAME spelling as source read.
var sourceActivateCmd = &cobra.Command{
	Use: "activate TYPE NAME", Short: "Activate an ABAP source object",
	Args: cobra.ExactArgs(2),
	RunE: runSourceActivate,
}

func init() {
	sourceCmd.AddCommand(sourceActivateCmd)
	addCallTimeoutFlag(sourceActivateCmd)
}

func runSourceActivate(cmd *cobra.Command, args []string) error {
	params, err := resolveSystemParams(cmd)
	if err != nil {
		return err
	}
	client, err := getClient(params)
	if err != nil {
		return err
	}
	objectURL, name, err := client.ResolveObjectRef(strings.Join(args, " "))
	if err != nil {
		return err
	}
	budget, err := resolveCallTimeout(cmd)
	if err != nil {
		return err
	}
	ctx, cancel := withWriteBudget(cmd.Context(), budget)
	defer cancel()
	result, err := client.ActivateExisting(ctx, objectURL, name)
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		return err
	}
	cmd.Println(string(data))
	if err := adt.ActivationResultError(result); err != nil {
		return fmt.Errorf("%w", err)
	}
	return nil
}
