package resolve

import "github.com/c3y1huang/longhorn-timeline/internal/bundle"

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
	if err := b.ReadYAML(podsFile, &list); err != nil {
		return nil, err
	}

	nodes := make(map[string]string, len(list.Items))
	for _, pod := range list.Items {
		nodes[pod.Metadata.Name] = pod.Spec.NodeName
	}
	return nodes, nil
}

// dataEngineLabel is the label that longhorn-manager puts on a pod that
// works for one data engine, such as an instance-manager pod.
const dataEngineLabel = "longhorn.io/data-engine"

// PodDataEngines returns the data engine of each pod in the longhorn-system
// namespace that works for one data engine. The result maps a pod name to
// v1 or v2, for example instance-manager-0a1b2c3d to v2.
//
// A pod that does not say its data engine is not in the map.
//
// PodDataEngines returns an error if the bundle has no pods.yaml.
func PodDataEngines(b *bundle.Bundle) (map[string]string, error) {
	var list struct {
		Items []struct {
			Metadata struct {
				Name   string            `yaml:"name"`
				Labels map[string]string `yaml:"labels"`
			} `yaml:"metadata"`
		} `yaml:"items"`
	}
	if err := b.ReadYAML(podsFile, &list); err != nil {
		return nil, err
	}

	dataEngines := map[string]string{}
	for _, pod := range list.Items {
		if dataEngine := pod.Metadata.Labels[dataEngineLabel]; dataEngine != "" {
			dataEngines[pod.Metadata.Name] = dataEngine
		}
	}
	return dataEngines, nil
}
