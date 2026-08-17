package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

type apiClient struct {
	base       string
	adminToken string
	http       *http.Client
}

func execute(args []string, out io.Writer) error {
	return executeWithClient(args, out, &http.Client{Timeout: 30 * time.Second})
}

func executeWithClient(args []string, out io.Writer, httpClient *http.Client) error {
	client := &apiClient{http: httpClient}
	root := &cobra.Command{Use: "cyberfield", SilenceUsage: true, SilenceErrors: true}
	root.SetOut(out)
	root.PersistentFlags().StringVar(&client.base, "api", "http://127.0.0.1:9880", "CyberField API URL")
	root.PersistentFlags().StringVar(&client.adminToken, "admin-token", os.Getenv("CYBERFIELD_ADMIN_TOKEN"), "CyberField administrator token")
	root.AddCommand(scenarioCommand(client, out), sandboxCommand(client, out))
	root.SetArgs(args)
	if err := root.Execute(); err != nil {
		return err
	}
	parsed, err := url.Parse(client.base)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return fmt.Errorf("--api must be an HTTP(S) URL")
	}
	return nil
}

func (c *apiClient) do(method, path string, input, output any) error {
	var body io.Reader
	if input != nil {
		encoded, err := json.Marshal(input)
		if err != nil {
			return err
		}
		body = bytes.NewReader(encoded)
	}
	parsed, err := url.Parse(c.base)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return fmt.Errorf("--api must be an HTTP(S) URL")
	}
	req, err := http.NewRequest(method, strings.TrimRight(c.base, "/")+path, body)
	if err != nil {
		return err
	}
	if input != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	c.authenticate(req)
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		raw, err := readResponse(resp.Body)
		if err != nil {
			return err
		}
		var apiErr struct {
			Message string `json:"message"`
		}
		if decodeSingleJSON(raw, &apiErr) == nil && apiErr.Message != "" {
			return fmt.Errorf("API: %s", apiErr.Message)
		}
		return fmt.Errorf("API returned %s", resp.Status)
	}
	if output != nil {
		raw, err := readResponse(resp.Body)
		if err != nil {
			return err
		}
		return decodeSingleJSON(raw, output)
	}
	return nil
}

func (c *apiClient) doRaw(method, path string, input []byte, contentType string, output any) error {
	parsed, err := url.Parse(c.base)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return fmt.Errorf("--api must be an HTTP(S) URL")
	}
	req, err := http.NewRequest(method, strings.TrimRight(c.base, "/")+path, bytes.NewReader(input))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", contentType)
	c.authenticate(req)
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, readErr := readResponse(resp.Body)
	if readErr != nil {
		return readErr
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var apiErr struct {
			Message string `json:"message"`
		}
		if decodeSingleJSON(raw, &apiErr) == nil && apiErr.Message != "" {
			return fmt.Errorf("API: %s", apiErr.Message)
		}
		return fmt.Errorf("API returned %s", resp.Status)
	}
	if output != nil {
		return decodeSingleJSON(raw, output)
	}
	return nil
}

func (c *apiClient) authenticate(req *http.Request) {
	if c.adminToken != "" {
		req.Header.Set("Authorization", "Bearer "+c.adminToken)
	}
}

func readResponse(body io.Reader) ([]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(body, (2<<20)+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > 2<<20 {
		return nil, fmt.Errorf("API response exceeds 2 MiB")
	}
	return raw, nil
}

func decodeSingleJSON(raw []byte, output any) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	if err := decoder.Decode(output); err != nil {
		return err
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return fmt.Errorf("API response contains trailing JSON")
	}
	return nil
}

type sandboxView struct{ ID, State string }

func sortedSandboxes(items []sandboxView) []sandboxView {
	sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
	return items
}
