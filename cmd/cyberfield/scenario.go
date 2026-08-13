package main

import (
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/pku-asal/cyberfield/internal/infra/artifact"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

func scenarioCommand(client *apiClient, out io.Writer) *cobra.Command {
	cmd := &cobra.Command{Use: "scenario"}
	cmd.AddCommand(&cobra.Command{Use: "publish <directory>", Args: cobra.ExactArgs(1), RunE: func(_ *cobra.Command, args []string) error {
		manifestBytes, err := os.ReadFile(filepath.Join(args[0], "scenario.yaml"))
		if err != nil {
			return err
		}
		var manifest struct{ Name, Provider, Source string }
		if err := yaml.Unmarshal(manifestBytes, &manifest); err != nil {
			return err
		}
		if manifest.Name == "" || manifest.Provider == "" || manifest.Source == "" {
			return fmt.Errorf("scenario manifest requires name, provider, and source")
		}
		cleanSource := filepath.Clean(manifest.Source)
		if filepath.IsAbs(cleanSource) || cleanSource == ".." || strings.HasPrefix(cleanSource, ".."+string(filepath.Separator)) {
			return fmt.Errorf("scenario source must stay within its directory")
		}
		root, err := filepath.EvalSymlinks(args[0])
		if err != nil {
			return err
		}
		source, err := filepath.EvalSymlinks(filepath.Join(root, cleanSource))
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(root, source)
		if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
			return fmt.Errorf("scenario source must stay within its directory")
		}
		bundle, descriptor, err := artifact.BuildBundle(root)
		if err != nil {
			return err
		}
		var response struct {
			ID string `json:"id"`
		}
		if err := client.do(http.MethodPost, "/v1/scenarios/"+url.PathEscape(manifest.Name)+"/revisions", map[string]any{"provider": manifest.Provider, "source": manifest.Source, "bundle": base64.StdEncoding.EncodeToString(bundle), "bundle_digest": descriptor.Digest, "bundle_size": descriptor.Size, "manifest_version": descriptor.ManifestVersion}, &response); err != nil {
			return err
		}
		_, err = fmt.Fprintln(out, response.ID)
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
