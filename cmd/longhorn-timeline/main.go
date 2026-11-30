package main

import (
	"errors"
	"fmt"
	"os"
	"runtime/debug"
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
		// Setting Version adds the --version flag.
		Version: version(),
	}
	cmd.AddCommand(newListCmd(), newShowCmd())
	return cmd
}

// version returns the git commit that the binary was built from:
//
//	7992df2         built from a clean checkout
//	7992df2-dirty   built from a checkout with uncommitted changes
//	unknown         the commit is not known
//
// Go records the commit in the binary when "go build" runs in a git
// checkout. It does not record it for "go run", so that prints unknown.
func version() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "unknown"
	}

	var commit string
	var dirty bool
	for _, setting := range info.Settings {
		switch setting.Key {
		case "vcs.revision":
			commit = setting.Value
		case "vcs.modified":
			dirty = setting.Value == "true"
		}
	}
	if commit == "" {
		return "unknown"
	}

	// Show the first 7 characters, as "git log --oneline" does.
	if len(commit) > 7 {
		commit = commit[:7]
	}
	if dirty {
		commit += "-dirty"
	}
	return commit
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
	cmd.Flags().StringVarP(&bundlePath, "bundle", "b", "", "path to the support bundle (zip file or extracted directory)")
	_ = cmd.MarkFlagRequired("bundle")
	return cmd
}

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
