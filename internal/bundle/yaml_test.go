package bundle

import (
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadYAML(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "supportbundle_test", "yamls", "volumes.yaml"),
		[]byte("items:\n- name: vol-1\n  nodeID: \"null\"\n- name: vol-2\n  nodeID: node-2\n"))
	writeFile(t, filepath.Join(dir, "supportbundle_test", "yamls", "bad.yaml"), []byte("items: [unclosed"))

	b, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()

	var got struct {
		Items []struct {
			Name   string `yaml:"name"`
			NodeID string `yaml:"nodeID"`
		} `yaml:"items"`
	}
	if err := b.ReadYAML("yamls/volumes.yaml", &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Items) != 2 || got.Items[0].Name != "vol-1" || got.Items[0].NodeID != "" || got.Items[1].NodeID != "node-2" {
		t.Errorf("ReadYAML() = %+v, want vol-1 without a node and vol-2 on node-2", got.Items)
	}

	if err := b.ReadYAML("yamls/missing.yaml", &got); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("ReadYAML() of a missing file = %v, want fs.ErrNotExist", err)
	}
	if err := b.ReadYAML("yamls/bad.yaml", &got); err == nil || !strings.Contains(err.Error(), `parse bundle file "yamls/bad.yaml"`) {
		t.Errorf("ReadYAML() of a file that is not YAML = %v, want it to name the file", err)
	}
}

func TestUnmarshalYAMLReadsNullTextAsEmpty(t *testing.T) {
	const data = `
quoted: "null"
singleQuoted: 'null'
plain: null
empty: ""
word: nullable
name: node-1
nested:
  list:
  - "null"
  - node-2
`
	var got struct {
		Quoted       string `yaml:"quoted"`
		SingleQuoted string `yaml:"singleQuoted"`
		Plain        string `yaml:"plain"`
		Empty        string `yaml:"empty"`
		Word         string `yaml:"word"`
		Name         string `yaml:"name"`
		Nested       struct {
			List []string `yaml:"list"`
		} `yaml:"nested"`
	}
	if err := unmarshalYAML([]byte(data), &got); err != nil {
		t.Fatal(err)
	}

	if got.Quoted != "" || got.SingleQuoted != "" || got.Plain != "" || got.Empty != "" {
		t.Errorf("quoted = %q, singleQuoted = %q, plain = %q, empty = %q, want all empty", got.Quoted, got.SingleQuoted, got.Plain, got.Empty)
	}
	if got.Word != "nullable" || got.Name != "node-1" {
		t.Errorf("word = %q, name = %q, want them unchanged", got.Word, got.Name)
	}
	if list := got.Nested.List; len(list) != 2 || list[0] != "" || list[1] != "node-2" {
		t.Errorf("nested list = %q, want an empty string and node-2", list)
	}
}

func TestUnmarshalYAMLEmptyFile(t *testing.T) {
	var got struct {
		Items []string `yaml:"items"`
	}
	if err := unmarshalYAML(nil, &got); err != nil || got.Items != nil {
		t.Errorf("unmarshalYAML() = %v with items %v, want no error and no items", err, got.Items)
	}
}

func TestUnmarshalYAMLBadFile(t *testing.T) {
	var got struct{}
	if err := unmarshalYAML([]byte("items: [unclosed"), &got); err == nil {
		t.Error("unmarshalYAML() returned no error for a file that is not YAML")
	}
}
