package main

import (
	"errors"
	"fmt"
	"os"

	"gopkg.in/yaml.v3"
)

var requiredOperations = []struct{ path, method string }{
	{"/v1/health", "get"},
	{"/v1/scenarios/{scenario}/revisions", "post"},
	{"/v1/scenario-revisions/{revision}/prepare", "post"},
	{"/v1/sandboxes", "get"},
	{"/v1/sandboxes/{sandbox}", "get"},
}

type document struct {
	OpenAPI    string                    `yaml:"openapi"`
	Info       map[string]any            `yaml:"info"`
	Paths      map[string]map[string]any `yaml:"paths"`
	Components struct {
		Schemas map[string]any `yaml:"schemas"`
	} `yaml:"components"`
}

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: validate-openapi <path>")
		os.Exit(2)
	}
	if err := validate(os.Args[1]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func validate(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var doc document
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return fmt.Errorf("parse OpenAPI document: %w", err)
	}
	if doc.OpenAPI != "3.1.0" {
		return fmt.Errorf("openapi must be 3.1.0, got %q", doc.OpenAPI)
	}
	if doc.Info["title"] == nil || doc.Info["version"] == nil {
		return errors.New("info.title and info.version are required")
	}
	for _, required := range requiredOperations {
		operation, ok := doc.Paths[required.path][required.method]
		if !ok || operation == nil {
			return fmt.Errorf("required operation %s %s is missing", required.method, required.path)
		}
	}
	for _, schema := range []string{"Error", "Sandbox", "ScenarioRevision", "PrepareResponse"} {
		if doc.Components.Schemas[schema] == nil {
			return fmt.Errorf("required schema %s is missing", schema)
		}
	}
	return nil
}
