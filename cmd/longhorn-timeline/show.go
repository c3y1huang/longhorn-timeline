package main

import (
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/c3y1huang/longhorn-timeline/internal/bundle"
	"github.com/c3y1huang/longhorn-timeline/internal/render"
	"github.com/c3y1huang/longhorn-timeline/internal/timeline"
)

var outputFormats = []string{"text", "json"}

func newShowCmd() *cobra.Command {
	var bundlePath, outputFormat string

	cmd := &cobra.Command{
		Use:     "show VOLUME",
		Short:   "Print the merged timeline for one volume",
		Example: "  longhorn-timeline show vol-1 --bundle supportbundle.zip",
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) != 1 {
				return fmt.Errorf("show needs one volume name, but got %d", len(args))
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if !slices.Contains(outputFormats, outputFormat) {
				return fmt.Errorf("invalid --output %q: must be one of %s", outputFormat, strings.Join(outputFormats, ", "))
			}

			b, err := bundle.Open(bundlePath)
			if err != nil {
				return err
			}
			defer b.Close()

			t, err := timeline.Build(b, args[0])
			if err != nil {
				return err
			}
			if outputFormat == "json" {
				return render.JSON(cmd.OutOrStdout(), t)
			}
			return render.Text(cmd.OutOrStdout(), t)
		},
	}
	cmd.Flags().StringVarP(&bundlePath, "bundle", "b", "", "path to the support bundle (zip file or extracted directory)")
	cmd.Flags().StringVarP(&outputFormat, "output", "o", "text", "output format: "+strings.Join(outputFormats, ", "))
	_ = cmd.MarkFlagRequired("bundle")
	return cmd
}
