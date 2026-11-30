package main

import (
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/c3y1huang/longhorn-timeline/internal/bundle"
	"github.com/c3y1huang/longhorn-timeline/internal/event"
	"github.com/c3y1huang/longhorn-timeline/internal/render"
	"github.com/c3y1huang/longhorn-timeline/internal/timeline"
)

var outputFormats = []string{"text", "json"}

func newShowCmd() *cobra.Command {
	var bundlePath, outputFormat string
	var sourceNames []string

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
			var shown []event.Source
			if cmd.Flags().Changed("source") {
				var err error
				if shown, err = parseSources(sourceNames); err != nil {
					return err
				}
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
			if shown != nil {
				t.ShowOnly(shown)
			}
			if outputFormat == "json" {
				return render.JSON(cmd.OutOrStdout(), t)
			}
			return render.Text(cmd.OutOrStdout(), t)
		},
	}
	cmd.Flags().StringVarP(&bundlePath, "bundle", "b", "", "path to the support bundle (zip file or extracted directory)")
	cmd.Flags().StringVarP(&outputFormat, "output", "o", "text", "output format: "+strings.Join(outputFormats, ", "))
	cmd.Flags().StringSliceVar(&sourceNames, "source", nil, "show only the events of these log sources: "+allSourceNames()+" (default all)")
	_ = cmd.MarkFlagRequired("bundle")
	return cmd
}

// parseSources checks the values of --source. An empty value is an error,
// so that a mistake such as --source "$UNSET" does not show everything.
func parseSources(names []string) ([]event.Source, error) {
	if len(names) == 0 {
		names = []string{""}
	}
	sources := make([]event.Source, 0, len(names))
	for _, name := range names {
		if !slices.Contains(timeline.Sources, event.Source(name)) {
			return nil, fmt.Errorf("invalid --source %q: must be one of %s", name, allSourceNames())
		}
		sources = append(sources, event.Source(name))
	}
	return sources, nil
}

// allSourceNames lists the values that --source accepts.
func allSourceNames() string {
	names := make([]string, 0, len(timeline.Sources))
	for _, s := range timeline.Sources {
		names = append(names, string(s))
	}
	return strings.Join(names, ", ")
}
