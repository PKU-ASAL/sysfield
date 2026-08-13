package main

import (
	"fmt"
	"io"
	"net/http"
	"net/url"

	"github.com/spf13/cobra"
)

func sandboxCommand(client *apiClient, out io.Writer) *cobra.Command {
	cmd := &cobra.Command{Use: "sandbox"}
	cmd.AddCommand(&cobra.Command{Use: "list", Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error {
		var response struct {
			Sandboxes []sandboxView `json:"sandboxes"`
		}
		if err := client.do(http.MethodGet, "/v1/sandboxes", nil, &response); err != nil {
			return err
		}
		for _, box := range sortedSandboxes(response.Sandboxes) {
			fmt.Fprintf(out, "%s\t%s\n", box.ID, box.State)
		}
		return nil
	}})
	cmd.AddCommand(&cobra.Command{Use: "inspect <sandbox-id>", Args: cobra.ExactArgs(1), RunE: func(_ *cobra.Command, args []string) error {
		var box sandboxView
		if err := client.do(http.MethodGet, "/v1/sandboxes/"+url.PathEscape(args[0]), nil, &box); err != nil {
			return err
		}
		_, err := fmt.Fprintf(out, "%s\t%s\n", box.ID, box.State)
		return err
	}})
	return cmd
}
