package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

type executionResult struct {
	ExitCode int    `json:"exit_code"`
	Stdout   string `json:"stdout,omitempty"`
	Stderr   string `json:"stderr,omitempty"`
	Encoding string `json:"encoding,omitempty"`
}
type execution struct {
	ID     string          `json:"id"`
	Status string          `json:"status"`
	Result executionResult `json:"result,omitempty"`
	Error  string          `json:"error,omitempty"`
}
type executionRequest struct {
	Argv           []string `json:"argv"`
	TimeoutSeconds int      `json:"timeout_seconds,omitempty"`
}
type filePutRequest struct {
	Path     string `json:"path"`
	Mode     string `json:"mode,omitempty"`
	Content  string `json:"content"`
	Encoding string `json:"encoding"`
	SHA256   string `json:"sha256"`
}
type filePutResult struct {
	ID     string `json:"id"`
	Status string `json:"status"`
}

func (e execution) stdout() []byte {
	b, _ := decodeResult(e.Result.Stdout, e.Result.Encoding)
	return b
}
func (e execution) stderr() []byte {
	b, _ := decodeResult(e.Result.Stderr, e.Result.Encoding)
	return b
}
func decodeResult(raw, encoding string) ([]byte, error) {
	if encoding == "base64" {
		return base64.StdEncoding.DecodeString(raw)
	}
	return []byte(raw), nil
}

type client struct {
	base      *url.URL
	token     string
	http      *http.Client
	pollDelay time.Duration
}

func newClient(raw, token string, h *http.Client) *client {
	u, _ := url.Parse(strings.TrimRight(raw, "/"))
	if h == nil {
		h = http.DefaultClient
	}
	return &client{base: u, token: token, http: h, pollDelay: 10 * time.Millisecond}
}
func escape(v string) string { return url.PathEscape(v) }
func (c *client) endpoint(path string) *url.URL {
	u := *c.base
	u.RawPath = strings.TrimRight(c.base.EscapedPath(), "/") + path
	decoded, _ := url.PathUnescape(u.RawPath)
	u.Path = decoded
	return &u
}
func (c *client) do(ctx context.Context, method, path string, body any, out any) error {
	var r io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		r = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.endpoint(path).String(), r)
	if err != nil {
		return err
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("sysbox API returned HTTP %d", resp.StatusCode)
	}
	if out != nil {
		return json.NewDecoder(resp.Body).Decode(out)
	}
	return nil
}

func (c *client) exec(ctx context.Context, topology, node string, argv []string, timeout time.Duration) (execution, error) {
	path := "/v1/topologies/" + escape(topology) + "/nodes/" + escape(node) + "/executions"
	var current execution
	if err := c.do(ctx, http.MethodPost, path, executionRequest{Argv: argv, TimeoutSeconds: int(timeout / time.Second)}, &current); err != nil {
		return current, err
	}
	delay := c.pollDelay
	for {
		if current.Status == "completed" || current.Status == "failed" || current.Status == "cancelled" {
			return current, nil
		}
		select {
		case <-ctx.Done():
			cancelCtx, cancel := context.WithTimeout(context.Background(), time.Second)
			_ = c.do(cancelCtx, http.MethodPost, "/v1/executions/"+escape(current.ID)+"/cancel", nil, nil)
			cancel()
			return current, ctx.Err()
		case <-time.After(delay):
		}
		if delay < time.Second {
			delay *= 2
		}
		if err := c.do(ctx, http.MethodGet, "/v1/executions/"+escape(current.ID), nil, &current); err != nil {
			if ctx.Err() != nil {
				c.cancelExecution(current.ID)
				return current, ctx.Err()
			}
			return current, err
		}
	}
}

func (c *client) cancelExecution(id string) {
	cancelCtx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_ = c.do(cancelCtx, http.MethodPost, "/v1/executions/"+escape(id)+"/cancel", nil, nil)
}

func (c *client) put(ctx context.Context, topology, node, src, dst, mode string) (filePutResult, error) {
	var out filePutResult
	content, err := os.ReadFile(src)
	if err != nil {
		return out, fmt.Errorf("read source file: %w", err)
	}
	sum := sha256.Sum256(content)
	req := filePutRequest{Path: dst, Mode: mode, Content: base64.StdEncoding.EncodeToString(content), Encoding: "base64", SHA256: hex.EncodeToString(sum[:])}
	err = c.do(ctx, http.MethodPut, "/v1/topologies/"+escape(topology)+"/nodes/"+escape(node)+"/files", req, &out)
	return out, err
}
