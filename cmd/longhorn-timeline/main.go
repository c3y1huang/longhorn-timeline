package main

import (
	"os"
	"runtime/debug"

	"github.com/spf13/cobra"
)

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
