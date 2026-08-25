package scenario

import (
	"bytes"
	"io"

	"gopkg.in/yaml.v3"
)

type TopologyMetadata struct {
	Version int                    `yaml:"version" json:"version"`
	Nodes   []TopologyMetadataNode `yaml:"nodes" json:"nodes"`
	Links   []TopologyMetadataLink `yaml:"links" json:"links"`
}

type TopologyMetadataNode struct {
	ID    string `yaml:"id" json:"id"`
	Label string `yaml:"label" json:"label"`
	Kind  string `yaml:"kind" json:"kind"`
	Zone  string `yaml:"zone" json:"zone"`
}

type TopologyMetadataLink struct {
	ID     string `yaml:"id" json:"id"`
	Source string `yaml:"source" json:"source"`
	Target string `yaml:"target" json:"target"`
}

func ParseTopologyMetadata(raw []byte) (TopologyMetadata, error) {
	var metadata TopologyMetadata
	decoder := yaml.NewDecoder(bytes.NewReader(raw))
	decoder.KnownFields(true)
	if err := decoder.Decode(&metadata); err != nil {
		return TopologyMetadata{}, ErrInvalidScenarioRevision
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != nil && err != io.EOF {
		return TopologyMetadata{}, ErrInvalidScenarioRevision
	}
	return metadata, nil
}

func ValidateTopologyMetadata(raw []byte, logicalNodes []string) (TopologyMetadata, error) {
	metadata, err := ParseTopologyMetadata(raw)
	if err != nil {
		return TopologyMetadata{}, err
	}
	if metadata.Version != 1 || len(metadata.Nodes) == 0 {
		return TopologyMetadata{}, ErrInvalidScenarioRevision
	}
	logical := map[string]bool{}
	for _, node := range logicalNodes {
		logical[node] = true
	}
	seen := map[string]bool{}
	for _, node := range metadata.Nodes {
		if node.ID == "" || node.Label == "" || node.Kind == "" || node.Zone == "" || seen[node.ID] || !logical[node.ID] {
			return TopologyMetadata{}, ErrInvalidScenarioRevision
		}
		seen[node.ID] = true
	}
	seenLinks := map[string]bool{}
	for _, link := range metadata.Links {
		if link.ID == "" || link.Source == "" || link.Target == "" || seenLinks[link.ID] || !seen[link.Source] || !seen[link.Target] {
			return TopologyMetadata{}, ErrInvalidScenarioRevision
		}
		seenLinks[link.ID] = true
	}
	return metadata, nil
}
