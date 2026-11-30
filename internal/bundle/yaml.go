package bundle

import (
	"fmt"

	"go.yaml.in/yaml/v3"
)

// ReadYAML reads a YAML file from the bundle into out.
//
// Always use it for bundle files, and not yaml.Unmarshal. The bundle writes
// an empty string in an unusual way, as the word null in quotes:
//
//	nodeID: "null"
//
// yaml.Unmarshal reads that as the text "null", and the tool would then
// show a node named null. ReadYAML reads it as an empty string. It does
// this for every field in the file.
//
// One limit: an object or a node that is really named null also reads as
// empty. That name is not expected in a Longhorn cluster.
//
// If the file does not exist, the error matches fs.ErrNotExist.
func (b *Bundle) ReadYAML(name string, out any) error {
	data, err := b.ReadFile(name)
	if err != nil {
		return err
	}
	if err := unmarshalYAML(data, out); err != nil {
		return fmt.Errorf("parse bundle file %q: %w", name, err)
	}
	return nil
}

// unmarshalYAML reads YAML into out, and reads the text "null" as an empty
// string. See ReadYAML.
func unmarshalYAML(data []byte, out any) error {
	var document yaml.Node
	if err := yaml.Unmarshal(data, &document); err != nil {
		return err
	}
	if document.Kind == 0 {
		// The file is empty, so there is nothing to read.
		return nil
	}
	clearNullText(&document)
	return document.Decode(out)
}

// clearNullText changes every string value "null" to an empty string.
// It goes through node and everything inside it.
func clearNullText(node *yaml.Node) {
	if node.Kind == yaml.ScalarNode && node.Tag == "!!str" && node.Value == "null" {
		node.Value = ""
	}
	for _, child := range node.Content {
		clearNullText(child)
	}
}
