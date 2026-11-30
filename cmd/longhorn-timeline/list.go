package main

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"
)

var errNotImplemented = errors.New("not implemented")

func newListCmd() *cobra.Command {
	var bundlePath string

	cmd := &cobra.Command{
		Use:   "list",
		Short: "Show the volumes and log sources found in a support bundle",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return fmt.Errorf("list --bundle %q: %w", bundlePath, errNotImplemented)
		},
	}
	cmd.Flags().StringVarP(&bundlePath, "bundle", "b", "", "path to the support bundle (zip file or extracted directory)")
	_ = cmd.MarkFlagRequired("bundle")
	return cmd
}
