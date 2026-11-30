// Package kernel turns kernel log lines into timeline events.
// The kernel lines are in the system log of each node.
package kernel

import (
	"cmp"
	"errors"
	"regexp"
	"slices"
	"strconv"

	"github.com/c3y1huang/longhorn-timeline/internal/bundle"
)

// SkipReason is the reason why the tool does not read a log file.
type SkipReason string

const (
	// SkipCompressed means that the file is compressed.
	// The tool cannot read compressed files.
	SkipCompressed SkipReason = "compressed"

	// SkipTimeFormat means that the lines of the file start with a time
	// in a format that the tool cannot read. See parseTime.
	SkipTimeFormat SkipReason = "time format not supported"
)

// LogFile is one system log file, with the node it belongs to.
type LogFile struct {
	Path string // path of the file in the bundle
	Node string // node the log comes from

	// Skip is the reason why the tool does not read this file.
	// It is empty when the tool reads the file.
	Skip SkipReason
}

// logPath matches the path of a system log file. The file is inside the zip
// of its node:
//
//	nodes/node-1.zip/node-1/logs/messages
//	nodes/node-1.zip/node-1/logs/messages-20250608.xz
//	nodes/node-1.zip/node-1/logs/syslog.2.gz
//	nodes/node-1.zip/node-1/logs/kernel.log.1
//
// The file name depends on the Linux distribution of the node:
//
//	messages     SUSE, RHEL, Fedora
//	syslog       Debian, Ubuntu
//	kernel.log   Harvester
//
// A rotated file has a date or a number after the name.
// A compressed file ends in .xz or .gz.
//
// The pattern has five groups:
//  1. The node name. It is the name of the node zip.
//  2. The file name: messages, syslog, or kernel.log.
//  3. The date of a rotated file, for example 20250608.
//  4. The number of a rotated file, for example 2.
//  5. The ending .xz or .gz, if the file is compressed.
var logPath = regexp.MustCompile(`^nodes/([^/]+)\.zip/[^/]+/logs/(messages|syslog|kernel\.log)(?:-(\d{8})|\.(\d{1,9}))?(\.xz|\.gz)?$`)

// LogFiles returns the system log files in the bundle, in the order to read
// them:
//   - One node after the other.
//   - For each node, the oldest file first.
//
// Read the files in this order. An early line can say which volume a device
// belongs to, and later lines about that device depend on it.
//
// A file that the tool does not read is also in the result, with Skip set,
// so that the caller can report it. To find out if the tool can read the
// times in a file, LogFiles reads the first line of the file.
//
// A node without a system log has no file in the result. That is not an
// error.
func LogFiles(b *bundle.Bundle) ([]LogFile, error) {
	paths, err := b.Files()
	if err != nil {
		return nil, err
	}

	type foundFile struct {
		LogFile
		name     string // messages, syslog, or kernel.log
		rotation int    // one of the constants below
		date     string // date of a rotated file, or empty
		number   int    // number of a rotated file, or 0
	}
	// A rotated file is older than the file with the plain name, so it is
	// read first.
	//
	// No bundle seen so far has both dates and numbers for one file name.
	// If one does, the files with a date are read first.
	const (
		rotatedWithDate = iota
		rotatedWithNumber
		notRotated
	)

	var found []foundFile
	for _, path := range paths {
		m := logPath.FindStringSubmatch(path)
		if m == nil {
			continue
		}
		f := foundFile{LogFile: LogFile{Path: path, Node: m[1]}, name: m[2], rotation: notRotated}
		switch {
		case m[3] != "":
			f.rotation, f.date = rotatedWithDate, m[3]
		case m[4] != "":
			f.rotation = rotatedWithNumber
			f.number, _ = strconv.Atoi(m[4]) // m[4] has only digits, so this cannot fail
		}
		if m[5] != "" {
			f.Skip = SkipCompressed
		}
		found = append(found, f)
	}

	slices.SortFunc(found, func(x, y foundFile) int {
		return cmp.Or(
			cmp.Compare(x.Node, y.Node),
			cmp.Compare(x.name, y.name),
			cmp.Compare(x.rotation, y.rotation),
			cmp.Compare(x.date, y.date),     // an earlier date is older
			cmp.Compare(y.number, x.number), // a higher number is older
		)
	})

	var files []LogFile
	for _, f := range found {
		if f.Skip == "" {
			supported, err := hasSupportedTimeFormat(b, f.Path)
			if err != nil {
				return nil, err
			}
			if !supported {
				f.Skip = SkipTimeFormat
			}
		}
		files = append(files, f.LogFile)
	}
	return files, nil
}

// errStopReading tells bundle.ReadLines to stop reading the file.
// It is a signal to stop, not a failure.
var errStopReading = errors.New("stop reading")

// hasSupportedTimeFormat reports whether the tool can read the times in the
// file. It looks at the first line only. In the bundles seen so far, all
// lines of a file have the same time format.
//
// A file that is empty, or that starts with an empty line, counts as
// supported.
func hasSupportedTimeFormat(b *bundle.Bundle, path string) (bool, error) {
	first := ""
	err := b.ReadLines(path, func(line bundle.Line) error {
		first = line.Text
		return errStopReading
	})
	if err != nil && !errors.Is(err, errStopReading) {
		return false, err
	}
	return first == "" || startsWithTime(first), nil
}
