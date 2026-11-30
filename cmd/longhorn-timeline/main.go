package main

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/c3y1huang/longhorn-timeline/internal/bundle"
	"github.com/c3y1huang/longhorn-timeline/internal/render"
	"github.com/c3y1huang/longhorn-timeline/internal/timeline"
)

var errNotImplemented = errors.New("not implemented")

var outputFormats = []string{"text", "json"}

func main() {
	// cobra prints the error itself, so only the exit code is set here.
	if err := newRootCmd().Execute(); err != nil {
		os.Exit(1)
	}
}

func newRootCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "longhorn-timeline",
		Short: "Reconstruct an ordered timeline of volume state transitions from a Longhorn support bundle",
		// An error message names the problem; a usage dump after it would only hide it.
		SilenceUsage: true,
	}
	cmd.AddCommand(newListCmd(), newShowCmd())
	return cmd
}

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
	cmd.Flags().StringVar(&bundlePath, "bundle", "", "path to the support bundle (zip file or extracted directory)")
	_ = cmd.MarkFlagRequired("bundle")
	return cmd
}

func newShowCmd() *cobra.Command {
	var bundlePath, volumeName, outputFormat string

	cmd := &cobra.Command{
		Use:   "show",
		Short: "Print the merged timeline for one volume",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if !slices.Contains(outputFormats, outputFormat) {
				return fmt.Errorf("invalid --output %q: must be one of %s", outputFormat, strings.Join(outputFormats, ", "))
			}

			b, err := bundle.Open(bundlePath)
			if err != nil {
				return err
			}
			defer b.Close()

			t, err := timeline.Build(b, volumeName)
			if err != nil {
				return err
			}
			if outputFormat == "json" {
				return render.JSON(cmd.OutOrStdout(), t)
			}
			return render.Text(cmd.OutOrStdout(), t)
		},
	}
	cmd.Flags().StringVar(&bundlePath, "bundle", "", "path to the support bundle (zip file or extracted directory)")
	cmd.Flags().StringVar(&volumeName, "volume", "", "name of the volume to show")
	cmd.Flags().StringVar(&outputFormat, "output", "text", "output format: "+strings.Join(outputFormats, ", "))
	_ = cmd.MarkFlagRequired("bundle")
	_ = cmd.MarkFlagRequired("volume")
	return cmd
}
