package main

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/pku-asal/cyberfield/internal/domain/scenario"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

func scenarioCommand(client *apiClient, out io.Writer) *cobra.Command {
	cmd := &cobra.Command{Use: "scenario"}
	load := func(directory string) (string, []byte, error) {
		manifestBytes, err := os.ReadFile(filepath.Join(directory, "scenario.yaml"))
		if err != nil {
			return "", nil, err
		}
		var manifest struct{ Name, Provider, Source string }
		if err := yaml.Unmarshal(manifestBytes, &manifest); err != nil {
			return "", nil, err
		}
		if manifest.Name == "" || manifest.Provider == "" || manifest.Source == "" {
			return "", nil, fmt.Errorf("scenario manifest requires name, provider, and source")
		}
		cleanSource := filepath.Clean(manifest.Source)
		if filepath.IsAbs(cleanSource) || cleanSource == ".." || strings.HasPrefix(cleanSource, ".."+string(filepath.Separator)) {
			return "", nil, fmt.Errorf("scenario source must stay within its directory")
		}
		root, err := filepath.EvalSymlinks(directory)
		if err != nil {
			return "", nil, err
		}
		source, err := filepath.EvalSymlinks(filepath.Join(root, cleanSource))
		if err != nil {
			return "", nil, err
		}
		relative, err := filepath.Rel(root, source)
		if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
			return "", nil, fmt.Errorf("scenario source must stay within its directory")
		}
		bundle, _, err := scenario.BuildBundle(root)
		if err != nil {
			return "", nil, err
		}
		return manifest.Name, bundle, nil
	}
	resolve := func(directory string) (string, error) {
		name, bundle, err := load(directory)
		if err != nil {
			return "", err
		}
		var response struct {
			ID string `json:"id"`
		}
		if err := client.doRaw(http.MethodPut, "/v1/scenarios/"+url.PathEscape(name)+"/revisions/bundle/resolve", bundle, "application/gzip", &response); err != nil {
			return "", err
		}
		if response.ID == "" {
			return "", fmt.Errorf("scenario resolution returned no Revision ID")
		}
		return response.ID, nil
	}
	cmd.AddCommand(&cobra.Command{Use: "resolve <directory>", Args: cobra.ExactArgs(1), RunE: func(_ *cobra.Command, args []string) error {
		id, err := resolve(args[0])
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(out, id)
		return err
	}})
	cmd.AddCommand(&cobra.Command{Use: "publish <directory>", Args: cobra.ExactArgs(1), RunE: func(_ *cobra.Command, args []string) error {
		name, bundle, err := load(args[0])
		if err != nil {
			return err
		}
		var response struct {
			ID string `json:"id"`
		}
		if err := client.doRaw(http.MethodPut, "/v1/scenarios/"+url.PathEscape(name)+"/revisions/bundle", bundle, "application/gzip", &response); err != nil {
			return err
		}
		_, err = fmt.Fprintln(out, response.ID)
		return err
	}})
	cmd.AddCommand(&cobra.Command{Use: "verify <directory>", Args: cobra.ExactArgs(1), RunE: func(_ *cobra.Command, args []string) error {
		problems := scenario.VerifyScenarioDirectory(args[0])
		for _, problem := range problems {
			fmt.Fprintln(out, problem)
		}
		if len(problems) > 0 {
			return fmt.Errorf("scenario 校验未通过（%d 个问题）", len(problems))
		}
		_, err := fmt.Fprintln(out, "scenario 校验通过")
		return err
	}})
	instances := 2
	prepare := &cobra.Command{Use: "prepare <revision-id>", Args: cobra.ExactArgs(1), RunE: func(_ *cobra.Command, args []string) error {
		var response struct {
			IDs []string `json:"sandbox_ids"`
		}
		if err := client.do(http.MethodPost, "/v1/scenario-revisions/"+url.PathEscape(args[0])+"/prepare", map[string]int{"instances": instances}, &response); err != nil {
			return err
		}
		for _, id := range response.IDs {
			fmt.Fprintln(out, id)
		}
		return nil
	}}
	prepare.Flags().IntVar(&instances, "instances", 2, "number of sandbox instances")
	cmd.AddCommand(prepare)
	return cmd
}
