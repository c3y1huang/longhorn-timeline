package bundle

import (
	"archive/zip"
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	managerLog = "logs/longhorn-system/manager-a/manager.log"
	dmesgLog   = "nodes/node-1.zip/node-1/logs/dmesg.log"

	longLineLen = 200_000 // above the 64 KB limit of bufio.Scanner
)

// bundleFiles mirrors the real layout: one top-level directory, a pod log, and a zip per node.
func bundleFiles(t *testing.T) map[string]string {
	t.Helper()
	nodeZip := zipBytes(t, map[string]string{"node-1/logs/dmesg.log": "k1\nk2"})
	return map[string]string{
		"supportbundle_test/" + managerLog:    "one\r\ntwo\n" + strings.Repeat("x", longLineLen) + "\n",
		"supportbundle_test/nodes/node-1.zip": string(nodeZip),
	}
}

func TestBundle(t *testing.T) {
	files := bundleFiles(t)

	zipPath := filepath.Join(t.TempDir(), "bundle.zip")
	writeFile(t, zipPath, zipBytes(t, files))

	dirPath := t.TempDir()
	for name, content := range files {
		writeFile(t, filepath.Join(dirPath, name), []byte(content))
	}

	for form, path := range map[string]string{"zip": zipPath, "directory": dirPath} {
		t.Run(form, func(t *testing.T) {
			b, err := Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer b.Close()

			got, err := b.Files()
			if err != nil {
				t.Fatal(err)
			}
			if want := []string{managerLog, dmesgLog}; !slices.Equal(got, want) {
				t.Errorf("Files() = %v, want %v", got, want)
			}

			lines := readAll(t, b, managerLog)
			if len(lines) != 3 {
				t.Fatalf("%s: got %d lines, want 3", managerLog, len(lines))
			}
			if want := (Line{File: managerLog, Number: 1, Text: "one"}); lines[0] != want {
				t.Errorf("line 1 = %+v, want %+v", lines[0], want)
			}
			if lines[1].Text != "two" {
				t.Errorf("line 2 text = %q, want %q", lines[1].Text, "two")
			}
			if len(lines[2].Text) != longLineLen {
				t.Errorf("line 3 length = %d, want %d", len(lines[2].Text), longLineLen)
			}

			// The nested file has no trailing newline; the last line must still be returned.
			want := []Line{
				{File: dmesgLog, Number: 1, Text: "k1"},
				{File: dmesgLog, Number: 2, Text: "k2"},
			}
			if got := readAll(t, b, dmesgLog); !slices.Equal(got, want) {
				t.Errorf("%s = %+v, want %+v", dmesgLog, got, want)
			}
		})
	}
}

func TestReadLinesStopsOnCallbackError(t *testing.T) {
	b := openDirBundle(t)
	errStop := errors.New("stop")

	calls := 0
	err := b.ReadLines(managerLog, func(Line) error {
		calls++
		return errStop
	})
	if !errors.Is(err, errStop) || calls != 1 {
		t.Errorf("ReadLines() = %v after %d calls, want %v after 1 call", err, calls, errStop)
	}
}

func TestReadLinesMissingFile(t *testing.T) {
	b := openDirBundle(t)
	for _, name := range []string{"logs/missing.log", "nodes/node-1.zip/missing.log", "nodes/missing.zip/a.log"} {
		if err := b.ReadLines(name, func(Line) error { return nil }); err == nil {
			t.Errorf("ReadLines(%q) returned no error", name)
		}
	}
}

func TestReadFile(t *testing.T) {
	b := openDirBundle(t)

	got, err := b.ReadFile(dmesgLog)
	if err != nil {
		t.Fatal(err)
	}
	if want := "k1\nk2"; string(got) != want {
		t.Errorf("ReadFile(%q) = %q, want %q", dmesgLog, got, want)
	}

	if _, err := b.ReadFile("logs/missing.log"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("ReadFile() of a missing file = %v, want fs.ErrNotExist", err)
	}
}

func TestOpenMissingPath(t *testing.T) {
	if _, err := Open(filepath.Join(t.TempDir(), "missing.zip")); err == nil {
		t.Error("Open() of a missing path returned no error")
	}
}

// A nested zip can fail in two ways. In both, the error must name the zip.
func TestFilesNamesBadNestedZip(t *testing.T) {
	tests := []struct {
		name    string
		makeZip func(t *testing.T, path string)
		want    string
	}{
		{
			name: "cannot be read",
			// A link to a file that does not exist is listed, but cannot be read.
			makeZip: func(t *testing.T, path string) {
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(filepath.Join(t.TempDir(), "missing"), path); err != nil {
					t.Fatal(err)
				}
			},
			want: `read nested zip "nodes/node-1.zip"`,
		},
		{
			name:    "is not a zip",
			makeZip: func(t *testing.T, path string) { writeFile(t, path, []byte("not a zip")) },
			want:    `open nested zip "nodes/node-1.zip"`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			writeFile(t, filepath.Join(dir, "supportbundle_test", managerLog), []byte("one\n"))
			tt.makeZip(t, filepath.Join(dir, "supportbundle_test", "nodes", "node-1.zip"))

			b, err := Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer b.Close()

			if _, err := b.Files(); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("Files() error = %v, want it to contain %s", err, tt.want)
			}
		})
	}
}

func openDirBundle(t *testing.T) *Bundle {
	t.Helper()
	dir := t.TempDir()
	for name, content := range bundleFiles(t) {
		writeFile(t, filepath.Join(dir, name), []byte(content))
	}
	b, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Close() })
	return b
}

func readAll(t *testing.T, b *Bundle, name string) []Line {
	t.Helper()
	var lines []Line
	if err := b.ReadLines(name, func(l Line) error {
		lines = append(lines, l)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return lines
}

func zipBytes(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func writeFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}
