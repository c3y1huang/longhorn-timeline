// Package bundle reads the files in a Longhorn support bundle.
package bundle

import (
	"archive/zip"
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"
)

const zipExt = ".zip"

// Line is a single line from a bundle file, along with its file path and line number.
type Line struct {
	File   string // path relative to the bundle root
	Number int    // starts at 1
	Text   string // without the line ending
}

// Bundle is an open support bundle. Use it from one goroutine at a time.
type Bundle struct {
	root   fs.FS
	closer io.Closer              // nil when the bundle is a directory
	nested map[string]*zip.Reader // zips inside the bundle, opened on first use
}

// Open opens a support bundle, which can be a zip file or an extracted directory.
func Open(path string) (*Bundle, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("open bundle: %w", err)
	}

	b := &Bundle{nested: map[string]*zip.Reader{}}
	if info.IsDir() {
		b.root = os.DirFS(path)
	} else {
		zr, err := zip.OpenReader(path)
		if err != nil {
			return nil, fmt.Errorf("open bundle %q as zip: %w", path, err)
		}
		b.root, b.closer = zr, zr
	}

	if b.root, err = bundleRoot(b.root); err != nil {
		_ = b.Close()
		return nil, fmt.Errorf("open bundle %q: %w", path, err)
	}
	return b, nil
}

// Close closes the bundle's zip file. It does nothing if the bundle is a directory.
func (b *Bundle) Close() error {
	if b.closer == nil {
		return nil
	}
	return b.closer.Close()
}

// Files returns the path of every file in the bundle, relative to the bundle root.
// Files inside a nested zip are listed as if the zip were a directory, for example
// nodes/node-1.zip/node-1/logs/dmesg.log. A zip inside a nested zip is listed as a
// plain file and is not opened.
func (b *Bundle) Files() ([]string, error) {
	var files []string
	err := walkFiles(b.root, func(path string) error {
		if !strings.HasSuffix(path, zipExt) {
			files = append(files, path)
			return nil
		}
		zr, err := b.nestedZip(path)
		if err != nil {
			return err
		}
		return walkFiles(zr, func(inner string) error {
			files = append(files, path+"/"+inner)
			return nil
		})
	})
	if err != nil {
		return nil, fmt.Errorf("list bundle files: %w", err)
	}
	return files, nil
}

// ReadLines calls fn once for each line of the file, in order.
// If fn returns an error, ReadLines stops and returns that error unchanged.
func (b *Bundle) ReadLines(name string, fn func(Line) error) error {
	f, err := b.open(name)
	if err != nil {
		return fmt.Errorf("open bundle file %q: %w", name, err)
	}
	defer f.Close()

	// bufio.Scanner fails on lines over 64 KB; ReadString has no line length limit.
	r := bufio.NewReader(f)
	for number := 1; ; number++ {
		text, err := r.ReadString('\n')
		atEOF := errors.Is(err, io.EOF)
		if err != nil && !atEOF {
			return fmt.Errorf("read bundle file %q line %d: %w", name, number, err)
		}
		if atEOF && text == "" {
			return nil
		}
		if err := fn(Line{File: name, Number: number, Text: strings.TrimRight(text, "\r\n")}); err != nil {
			return err
		}
		if atEOF {
			return nil
		}
	}
}

// ReadFile returns the whole content of a file.
func (b *Bundle) ReadFile(name string) ([]byte, error) {
	f, err := b.open(name)
	if err != nil {
		return nil, fmt.Errorf("open bundle file %q: %w", name, err)
	}
	defer f.Close()

	data, err := io.ReadAll(f)
	if err != nil {
		return nil, fmt.Errorf("read bundle file %q: %w", name, err)
	}
	return data, nil
}

func (b *Bundle) open(name string) (fs.File, error) {
	zipPath, inner, isNested := strings.Cut(name, zipExt+"/")
	if !isNested {
		return b.root.Open(name)
	}
	zr, err := b.nestedZip(zipPath + zipExt)
	if err != nil {
		return nil, err
	}
	return zr.Open(inner)
}

func (b *Bundle) nestedZip(path string) (*zip.Reader, error) {
	if zr, ok := b.nested[path]; ok {
		return zr, nil
	}
	// The nested zip is stored compressed inside the outer zip, so it cannot
	// be opened where it is. Unpack it into memory first, then open it there.
	data, err := fs.ReadFile(b.root, path)
	if err != nil {
		return nil, fmt.Errorf("read nested zip %q: %w", path, err)
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("open nested zip %q: %w", path, err)
	}
	b.nested[path] = zr
	return zr, nil
}

// bundleRoot returns the directory that holds the bundle's files.
//
// A bundle zip keeps everything inside one supportbundle_<id> directory.
// If the top level contains only that directory, bundleRoot returns it.
// Otherwise the top level is already the bundle root.
func bundleRoot(fsys fs.FS) (fs.FS, error) {
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, err
	}
	if len(entries) == 1 && entries[0].IsDir() {
		return fs.Sub(fsys, entries[0].Name())
	}
	return fsys, nil
}

func walkFiles(fsys fs.FS, fn func(path string) error) error {
	return fs.WalkDir(fsys, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		return fn(path)
	})
}
