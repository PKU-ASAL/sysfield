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

type responseRequirement struct {
	path, method, status, ref string
}

var requiredResponses = []responseRequirement{
	{"/v1/scenarios/{scenario}/revisions", "post", "413", "#/components/responses/RequestTooLarge"},
	{"/v1/scenarios/{scenario}/revisions", "post", "415", "#/components/responses/UnsupportedMediaType"},
	{"/v1/scenarios/{scenario}/revisions", "post", "500", "#/components/responses/InternalError"},
	{"/v1/scenario-revisions/{revision}/prepare", "post", "413", "#/components/responses/RequestTooLarge"},
	{"/v1/scenario-revisions/{revision}/prepare", "post", "415", "#/components/responses/UnsupportedMediaType"},
	{"/v1/scenario-revisions/{revision}/prepare", "post", "500", "#/components/responses/InternalError"},
	{"/v1/sandboxes", "get", "500", "#/components/responses/InternalError"},
	{"/v1/sandboxes/{sandbox}", "get", "500", "#/components/responses/InternalError"},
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
		if _, err := operationAt(doc, required.path, required.method); err != nil {
			return fmt.Errorf("required operation %s %s is missing", required.method, required.path)
		}
	}
	for _, required := range requiredResponses {
		operation, err := operationAt(doc, required.path, required.method)
		if err != nil {
			return err
		}
		responses, ok := operation["responses"].(map[string]any)
		if !ok {
			return fmt.Errorf("responses for %s %s are missing", required.method, required.path)
		}
		response, ok := responses[required.status].(map[string]any)
		if !ok || response["$ref"] != required.ref {
			return fmt.Errorf("response %s for %s %s must reference %s", required.status, required.method, required.path, required.ref)
		}
	}
	for _, required := range requiredOperations[1:3] {
		operation, err := operationAt(doc, required.path, required.method)
		if err != nil {
			return err
		}
		body, ok := operation["requestBody"].(map[string]any)
		if !ok || body["description"] != "Request body is limited to 2097152 bytes (2 MiB)." {
			return fmt.Errorf("request body for %s %s must document the 2097152 bytes limit", required.method, required.path)
		}
	}
	for _, schema := range []string{"Error", "Sandbox", "ScenarioRevision", "PrepareResponse"} {
		raw, ok := doc.Components.Schemas[schema]
		if !ok || raw == nil {
			return fmt.Errorf("required schema %s is missing", schema)
		}
		if _, ok := raw.(map[string]any); !ok {
			return fmt.Errorf("required schema %s must be an object", schema)
		}
	}
	return nil
}

func operationAt(doc document, path, method string) (map[string]any, error) {
	pathItem, ok := doc.Paths[path]
	if !ok || pathItem == nil {
		return nil, fmt.Errorf("path %s must be an object", path)
	}
	raw, ok := pathItem[method]
	if !ok {
		return nil, fmt.Errorf("operation %s %s is missing", method, path)
	}
	operation, ok := raw.(map[string]any)
	if !ok || operation == nil {
		return nil, fmt.Errorf("operation %s %s must be an object", method, path)
	}
	return operation, nil
}
