// Package logline reads the log lines that Longhorn's Go programs write,
// such as longhorn-manager.
//
// These programs write their log with the text format of the logrus
// library. Package logline reads only such a line: it starts with the
// field time, and a container runtime's timestamp can be in front of it.
// It does not read other lines that have key=value pairs.
package logline

import (
	"strconv"
	"strings"
	"time"
)

// Entry is one log line, split into its parts.
type Entry struct {
	Time    time.Time // when the line was written, in UTC; from time="..."
	Level   string    // debug, info, warning, error, or fatal
	Message string    // the text in msg="..."

	// Fields holds the other key=value pairs on the line,
	// for example volume=vol-1.
	Fields map[string]string
}

// timeKey is how every line begins that the program itself writes.
const timeKey = `time="`

// Parse splits a log line into its parts.
//
// A line looks like this:
//
//	time="2026-11-25T07:17:22.4734Z" level=info msg="Volume got new owner node-1" volume=vol-1
//
// A pod log has the container runtime's timestamp in front of each line.
// Parse skips that timestamp.
//
// Parse returns false if the line is in another format. That is normal:
// a log also contains lines from libraries, such as the Kubernetes client
// and the HTTP server in a longhorn-manager log.
func Parse(text string) (Entry, bool) {
	if !strings.HasPrefix(text, timeKey) {
		_, text, _ = strings.Cut(text, " ")
		if !strings.HasPrefix(text, timeKey) {
			return Entry{}, false
		}
	}

	entry := Entry{Fields: map[string]string{}}
	for rest := text; rest != ""; {
		key, value, next, ok := nextField(rest)
		if !ok {
			return Entry{}, false
		}
		rest = next

		switch key {
		case "time":
			t, err := time.Parse(time.RFC3339Nano, value)
			if err != nil {
				return Entry{}, false
			}
			entry.Time = t.UTC()
		case "level":
			entry.Level = value
		case "msg":
			entry.Message = value
		default:
			entry.Fields[key] = value
		}
	}
	return entry, true
}

// nextField reads the first key=value pair in s.
// It returns the key, the value, and the rest of s after the pair.
//
// logrus writes a pair in one of three ways:
//
//	key=value          the value has only letters, digits, and -._/@^+
//	key=               the value is empty
//	key="some value"   any other value, written as a quoted Go string
//
// logrus does not quote the key, so a key can contain spaces, as in
// instance manager=im-1. That is why nextField takes everything before the
// next "=" as the key.
func nextField(s string) (key, value, rest string, ok bool) {
	key, s, ok = strings.Cut(s, "=")
	if !ok {
		return "", "", "", false
	}

	if !strings.HasPrefix(s, `"`) {
		value, rest, _ = strings.Cut(s, " ")
		return key, value, rest, true
	}

	end := closingQuote(s)
	if end < 0 {
		return "", "", "", false
	}
	value, err := strconv.Unquote(s[:end+1])
	if err != nil {
		return "", "", "", false
	}
	return key, value, strings.TrimPrefix(s[end+1:], " "), true
}

// closingQuote looks for the quote that closes the quoted string at the
// start of s. It returns the position of that quote, or -1 if there is none.
//
// A quote written as \" belongs to the text and closes nothing. For example,
// in "say \"hi\"" only the last quote closes the string.
func closingQuote(s string) int {
	for i := 1; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++ // skip the character after a backslash
		case '"':
			return i
		}
	}
	return -1
}
