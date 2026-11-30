package main

import (
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/c3y1huang/longhorn-timeline/internal/bundle"
	"github.com/c3y1huang/longhorn-timeline/internal/contents"
	"github.com/c3y1huang/longhorn-timeline/internal/render"
)

func newListCmd() *cobra.Command {
	var bundlePath, outputFormat string

	cmd := &cobra.Command{
		Use:   "list",
		Short: "Show the volumes and log sources found in a support bundle",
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

			c, err := contents.Build(b)
			if err != nil {
				return err
			}
			if outputFormat == "json" {
				return render.ContentsJSON(cmd.OutOrStdout(), c)
			}
			return render.ContentsText(cmd.OutOrStdout(), c)
		},
	}
	cmd.Flags().StringVarP(&bundlePath, "bundle", "b", "", "path to the support bundle (zip file or extracted directory)")
	cmd.Flags().StringVarP(&outputFormat, "output", "o", "text", "output format: "+strings.Join(outputFormats, ", "))
	_ = cmd.MarkFlagRequired("bundle")
	return cmd
}
