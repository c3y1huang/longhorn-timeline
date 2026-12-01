package render

import (
	"fmt"
	"io"
	"text/tabwriter"
	"time"

	"github.com/c3y1huang/longhorn-timeline/internal/contents"
)

// ContentsText prints what is in a bundle: a few facts about the cluster,
// then the volumes, then the log files.
//
//	Longhorn:    v1.13.1
//	Kubernetes:  v1.37.2+k3s1
//	Collected:   2026-11-25T07:33:32Z
//
//	VOLUME  STATE     ROBUSTNESS  DATA ENGINE  NODE    ENGINES  ENGINE FRONTENDS  REPLICAS
//	vol-1   attached  healthy     v2           node-1  1        1                 3
//	vol-2   detached  faulted     v2           -       1        1                 3
//
//	LOG SOURCE  FILES  SKIPPED
//	manager     3      0
//	kernel      3      1
//	im          9      3
//
//	LOG SOURCE  NODE    FIRST LINE                LAST LINE                 FILE
//	manager     node-1  2026-11-25T07:17:22.459Z  2026-11-25T07:33:45.765Z  logs/longhorn-system/longhorn-manager-aaa/longhorn-manager.log
//	kernel      node-1  -                         -                         nodes/node-1.zip/node-1/logs/messages-20250608.xz (not read: compressed)
//
// It applies these rules:
//   - A line at the top is left out if the bundle does not have the value.
//   - A dash stands for a value that is empty, such as the node of a
//     detached volume.
//   - SKIPPED is the number of files that the tool does not read. JSON
//     lists the files and the reasons.
//   - The last table has one row for each log file. FIRST LINE and LAST
//     LINE are the earliest and the latest time on a line of the file. A
//     file says nothing about the time before and after them, so a gap
//     between two files of one node is a time with no log. A file that
//     the tool does not read has the reason after its path. The table
//     is left out if the bundle has no log file.
func ContentsText(w io.Writer, c *contents.Contents) error {
	facts := ""
	for _, fact := range []struct{ label, value string }{
		{"Longhorn:", c.LonghornVersion},
		{"Kubernetes:", c.KubernetesVersion},
		{"Collected:", c.CollectedAt},
	} {
		if fact.value != "" {
			facts += fmt.Sprintf("%-12s %s\n", fact.label, fact.value)
		}
	}
	if facts != "" {
		if _, err := fmt.Fprintln(w, facts); err != nil {
			return err
		}
	}

	// The table buffers the rows to find the width of each column.
	// A write error shows up in Flush. The empty line between the two tables
	// lets each table have its own column widths.
	table := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	if len(c.Volumes) == 0 {
		fmt.Fprintln(table, "No volumes in this bundle.")
	} else {
		fmt.Fprintln(table, "VOLUME\tSTATE\tROBUSTNESS\tDATA ENGINE\tNODE\tENGINES\tENGINE FRONTENDS\tREPLICAS")
		for _, v := range c.Volumes {
			fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%s\t%d\t%d\t%d\n",
				v.Name, orDash(v.State), orDash(v.Robustness), orDash(v.DataEngine), orDash(v.Node),
				v.Engines, v.EngineFrontends, v.Replicas)
		}
	}

	fmt.Fprintln(table)
	fmt.Fprintln(table, "LOG SOURCE\tFILES\tSKIPPED")
	files := 0
	for _, logs := range c.LogSources {
		fmt.Fprintf(table, "%s\t%d\t%d\n", logs.Source, len(logs.Files), logs.Skipped())
		files += len(logs.Files)
	}

	if files > 0 {
		fmt.Fprintln(table)
		fmt.Fprintln(table, "LOG SOURCE\tNODE\tFIRST LINE\tLAST LINE\tFILE")
		for _, logs := range c.LogSources {
			for _, f := range logs.Files {
				path := f.Path
				if f.Skip != "" {
					path += " (not read: " + f.Skip + ")"
				}
				fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%s\n", logs.Source, orDash(f.Node), timeOrDash(f.FirstTime), timeOrDash(f.LastTime), path)
			}
		}
	}
	return table.Flush()
}

// timeOrDash returns the time in the form of the timeline, or a dash for
// a file that has no time.
func timeOrDash(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	return t.UTC().Format(timeFormat)
}

// orDash returns a dash for an empty value, so that the table has no empty
// cell.
func orDash(value string) string {
	if value == "" {
		return "-"
	}
	return value
}

// ContentsJSON prints what is in a bundle with all of its fields:
//
//	{
//	  "longhornVersion": "v1.13.1",
//	  "kubernetesVersion": "v1.37.2+k3s1",
//	  "collectedAt": "2026-11-25T07:33:32Z",
//	  "volumes": [{"name": "vol-1", "state": "attached", ...}],
//	  "logSources": [{"source": "manager", "files": [{"path": "...", "node": "node-1"}]}, ...]
//	}
func ContentsJSON(w io.Writer, c *contents.Contents) error {
	return writeJSON(w, c)
}
