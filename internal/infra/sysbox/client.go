package sysbox

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

const maxResponseBytes = 4 << 20

type Client struct {
	base  *url.URL
	http  *http.Client
	token string
	user  string
	roles string
}

type responseError struct {
	Status  int
	Message string
	Class   error
}

func (e *responseError) Error() string {
	return fmt.Sprintf("sysbox returned %d: %s", e.Status, e.Message)
}

func (e *responseError) Unwrap() error { return e.Class }

func newClient(baseURL string, httpClient *http.Client) (*Client, error) {
	base, err := url.Parse(baseURL)
	if err != nil || base.Scheme == "" || base.Host == "" {
		return nil, fmt.Errorf("%w: invalid base URL", ErrPermanent)
	}
	if httpClient == nil {
		return nil, fmt.Errorf("%w: http client is required", ErrPermanent)
	}
	return &Client{base: base, http: httpClient}, nil
}

func (c *Client) request(ctx context.Context, method, path string, input, output any, mutation bool) error {
	return c.requestWithHeaders(ctx, method, path, input, output, mutation, nil)
}

func (c *Client) requestWithHeaders(ctx context.Context, method, path string, input, output any, mutation bool, headers http.Header) error {
	var body io.Reader
	if input != nil {
		data, err := json.Marshal(input)
		if err != nil {
			return fmt.Errorf("%w: encode request: %v", ErrPermanent, err)
		}
		body = bytes.NewReader(data)
	}
	target := *c.base
	setTargetPath(&target, c.base.Path, path)
	req, err := http.NewRequestWithContext(ctx, method, target.String(), body)
	if err != nil {
		return fmt.Errorf("%w: build request: %v", ErrPermanent, err)
	}
	if input != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for name, values := range headers {
		for _, value := range values {
			req.Header.Add(name, value)
		}
	}
	req.Header.Set("Accept", "application/json")
	c.authorize(req)
	resp, err := c.http.Do(req)
	if err != nil {
		if mutation {
			return fmt.Errorf("%w: %w: %v", coreAmbiguous(), ErrTransient, err)
		}
		return fmt.Errorf("%w: %v", ErrTransient, err)
	}
	defer resp.Body.Close()

	limited := io.LimitReader(resp.Body, maxResponseBytes+1)
	data, readErr := io.ReadAll(limited)
	if readErr != nil {
		if mutation {
			return fmt.Errorf("%w: %w: read response: %v", errAmbiguous, ErrTransient, readErr)
		}
		return fmt.Errorf("%w: read response: %v", ErrTransient, readErr)
	}
	if len(data) > maxResponseBytes {
		if mutation {
			return fmt.Errorf("%w: %w: response exceeds %d bytes", errAmbiguous, ErrProtocol, maxResponseBytes)
		}
		return fmt.Errorf("%w: response exceeds %d bytes", ErrProtocol, maxResponseBytes)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		statusErr := statusError(resp.StatusCode, data)
		if mutation && (resp.StatusCode == http.StatusRequestTimeout || resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500) {
			return fmt.Errorf("%w: %w", errAmbiguous, statusErr)
		}
		return statusErr
	}
	if output == nil {
		return nil
	}
	if len(data) == 0 {
		if mutation {
			return fmt.Errorf("%w: %w: empty response", errAmbiguous, ErrProtocol)
		}
		return fmt.Errorf("%w: empty response", ErrProtocol)
	}
	if err := json.Unmarshal(data, output); err != nil {
		if mutation {
			return fmt.Errorf("%w: %w: decode response: %v", errAmbiguous, ErrProtocol, err)
		}
		return fmt.Errorf("%w: decode response: %v", ErrProtocol, err)
	}
	return nil
}

func (c *Client) getText(ctx context.Context, path string) ([]byte, error) {
	target := *c.base
	setTargetPath(&target, c.base.Path, path)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("%w: build request: %v", ErrPermanent, err)
	}
	c.authorize(req)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrTransient, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("%w: read response: %v", ErrTransient, err)
	}
	if len(data) > maxResponseBytes {
		return nil, fmt.Errorf("%w: response exceeds limit", ErrProtocol)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, statusError(resp.StatusCode, data)
	}
	return data, nil
}

func (c *Client) authorize(req *http.Request) {
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	if c.user != "" {
		req.Header.Set("X-Sysbox-User", c.user)
	}
	if c.roles != "" {
		req.Header.Set("X-Sysbox-Roles", c.roles)
	}
}

func setTargetPath(target *url.URL, basePath, path string) {
	pathPart, query, _ := strings.Cut(path, "?")
	target.Path = strings.TrimRight(basePath, "/") + pathPart
	target.RawQuery = query
}

func statusError(status int, body []byte) error {
	message := http.StatusText(status)
	var envelope struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(body, &envelope) == nil && envelope.Error != "" {
		message = envelope.Error
	} else if trimmed := strings.TrimSpace(string(body)); trimmed != "" {
		if len(trimmed) > 1024 {
			trimmed = trimmed[:1024]
		}
		message = trimmed
	}
	class := ErrPermanent
	if status == http.StatusRequestTimeout || status == http.StatusTooManyRequests || status >= 500 {
		class = ErrTransient
	}
	return &responseError{Status: status, Message: message, Class: class}
}

// Kept behind a helper so client.go does not otherwise expose domain concepts.
func coreAmbiguous() error { return errAmbiguous }

var errAmbiguous = errors.New("ambiguous mutation")
