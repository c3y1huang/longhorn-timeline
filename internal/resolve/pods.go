package resolve

import (
	"fmt"

	"go.yaml.in/yaml/v3"

	"github.com/c3y1huang/longhorn-timeline/internal/bundle"
)

// podsFile is where the bundle lists the pods of the longhorn-system namespace.
const podsFile = "yamls/namespaced/longhorn-system/v1/pods.yaml"

// PodNodes returns the node that each pod in the longhorn-system namespace
// ran on. The result maps a pod name to a node name, for example
// longhorn-manager-abcde to node-1.
//
// A pod log does not say which node it comes from. To find out, look up the
// pod name in this map.
//
// PodNodes returns an error if the bundle has no pods.yaml.
func PodNodes(b *bundle.Bundle) (map[string]string, error) {
	data, err := b.ReadFile(podsFile)
	if err != nil {
		return nil, err
	}

	var list struct {
		Items []struct {
			Metadata struct {
				Name string `yaml:"name"`
			} `yaml:"metadata"`
			Spec struct {
				NodeName string `yaml:"nodeName"`
			} `yaml:"spec"`
		} `yaml:"items"`
	}
	if err := yaml.Unmarshal(data, &list); err != nil {
		return nil, fmt.Errorf("parse bundle file %q: %w", podsFile, err)
	}

	nodes := make(map[string]string, len(list.Items))
	for _, pod := range list.Items {
		nodes[pod.Metadata.Name] = pod.Spec.NodeName
	}
	return nodes, nil
}
