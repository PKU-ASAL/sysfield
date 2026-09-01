package sysbox

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/pku-asal/cyberfield/internal/domain/initialization"
)

const (
	maxGuestResponseBytes           = 4 << 20
	maxGuestFileBytes               = 16 << 20
	maxGuestExecutionTimeoutSeconds = 3600
	guestExecutionPollGrace         = 5 * time.Second
)

var (
	ErrGuestPollLimit = errors.New("sysbox guest execution polling limit reached")
	ErrGuestProtocol  = errors.New("invalid sysbox guest operation response")
)

type GuestTerminalStatus = initialization.GuestExecutionStatus

const (
	GuestCompleted GuestTerminalStatus = initialization.GuestExecutionCompleted
	GuestFailed    GuestTerminalStatus = initialization.GuestExecutionFailed
	GuestCancelled GuestTerminalStatus = initialization.GuestExecutionCancelled
)

type GuestExecRequest = initialization.GuestExecutionRequest
type GuestExecResult = initialization.GuestExecutionResult

type GuestExecutor struct {
	base         *url.URL
	http         *http.Client
	token        string
	pollInterval time.Duration
	maxPolls     int
}

func NewGuestExecutor(baseURL string, httpClient *http.Client, token string, pollInterval time.Duration, maxPolls int) (*GuestExecutor, error) {
	base, err := url.Parse(baseURL)
	if err != nil || (base.Scheme != "http" && base.Scheme != "https") || base.Host == "" || base.User != nil || base.RawQuery != "" || base.Fragment != "" {
		return nil, fmt.Errorf("%w: invalid base URL", ErrGuestProtocol)
	}
	if httpClient == nil || token == "" || pollInterval <= 0 || maxPolls <= 0 {
		return nil, fmt.Errorf("%w: HTTP client, token, positive poll interval and poll limit are required", ErrGuestProtocol)
	}
	return &GuestExecutor{base: base, http: httpClient, token: token, pollInterval: pollInterval, maxPolls: maxPolls}, nil
}

func (e *GuestExecutor) Exec(ctx context.Context, topology, node string, input GuestExecRequest) (GuestExecResult, error) {
	if !validCoordinate(topology) || !validCoordinate(node) || len(input.Argv) == 0 || input.Argv[0] == "" || input.TimeoutSeconds < 0 || input.TimeoutSeconds > maxGuestExecutionTimeoutSeconds {
		return GuestExecResult{}, fmt.Errorf("%w: invalid execution request", ErrGuestProtocol)
	}
	var created guestExecution
	path := "/v1/topologies/" + url.PathEscape(topology) + "/nodes/" + url.PathEscape(node) + "/executions"
	if err := e.jsonRequest(ctx, http.MethodPost, path, input, &created); err != nil {
		return GuestExecResult{}, err
	}
	if created.ID == "" {
		return GuestExecResult{}, ErrGuestProtocol
	}
	cancelRequired := true
	defer func() {
		if cancelRequired {
			e.cancelExecution(created.ID)
		}
	}()

	for poll := 0; poll < e.pollLimit(input.TimeoutSeconds); poll++ {
		if err := waitForPoll(ctx, e.pollInterval); err != nil {
			return GuestExecResult{}, err
		}
		var execution guestExecution
		if err := e.jsonRequest(ctx, http.MethodGet, "/v1/executions/"+url.PathEscape(created.ID), nil, &execution); err != nil {
			if ctx.Err() != nil {
				return GuestExecResult{}, ctx.Err()
			}
			return GuestExecResult{}, err
		}
		if execution.ID != created.ID {
			return GuestExecResult{}, fmt.Errorf("%w: execution identity mismatch", ErrGuestProtocol)
		}
		switch execution.Status {
		case "queued", "running":
			continue
		case "completed":
			if execution.ResultClass != "exit" {
				return GuestExecResult{}, fmt.Errorf("%w: completed execution has invalid result class", ErrGuestProtocol)
			}
			result, err := decodeGuestResult(execution)
			if err == nil {
				cancelRequired = false
			}
			return result, err
		case "failed":
			cancelRequired = false
			return GuestExecResult{Status: GuestFailed}, fmt.Errorf("sysbox guest execution failed: %s", safeMessage(execution.Error, e.token))
		case "cancelled":
			cancelRequired = false
			return GuestExecResult{Status: GuestCancelled}, fmt.Errorf("sysbox guest execution cancelled: %s", safeMessage(execution.Error, e.token))
		default:
			return GuestExecResult{}, fmt.Errorf("%w: unknown execution status", ErrGuestProtocol)
		}
	}
	return GuestExecResult{}, ErrGuestPollLimit
}

func (e *GuestExecutor) pollLimit(timeoutSeconds int) int {
	limit := e.maxPolls
	if timeoutSeconds <= 0 || e.pollInterval <= 0 {
		return limit
	}
	budget := time.Duration(timeoutSeconds)*time.Second + guestExecutionPollGrace
	dynamic := int((budget + e.pollInterval - 1) / e.pollInterval)
	if dynamic > limit {
		return dynamic
	}
	return limit
}

func (e *GuestExecutor) PutFile(ctx context.Context, topology, node, guestPath string, mode uint32, content []byte) error {
	if !validCoordinate(topology) || !validCoordinate(node) || !filepath.IsAbs(guestPath) || strings.ContainsRune(guestPath, 0) || filepath.Clean(guestPath) != guestPath || mode > 0777 {
		return fmt.Errorf("%w: invalid file request", ErrGuestProtocol)
	}
	if len(content) > maxGuestFileBytes {
		return fmt.Errorf("%w: file exceeds %d bytes", ErrGuestProtocol, maxGuestFileBytes)
	}
	sum := sha256.Sum256(content)
	query := url.Values{"path": {guestPath}, "mode": {fmt.Sprintf("%04o", mode)}}
	path := "/v1/topologies/" + url.PathEscape(topology) + "/nodes/" + url.PathEscape(node) + "/files?" + query.Encode()
	headers := http.Header{
		"Content-Type":     {"application/octet-stream"},
		"X-Content-SHA256": {hex.EncodeToString(sum[:])},
	}
	var response guestFileOperation
	if err := e.request(ctx, http.MethodPut, path, bytes.NewReader(content), headers, &response); err != nil {
		return err
	}
	if response.ID == "" || response.Status != "queued" {
		return fmt.Errorf("%w: invalid file operation", ErrGuestProtocol)
	}
	cancelRequired := true
	defer func() {
		if cancelRequired {
			e.cancelFileOperation(response.ID)
		}
	}()
	for poll := 0; poll < e.maxPolls; poll++ {
		if err := waitForPoll(ctx, e.pollInterval); err != nil {
			return err
		}
		var operation guestFileOperation
		if err := e.jsonRequest(ctx, http.MethodGet, "/v1/file-operations/"+url.PathEscape(response.ID), nil, &operation); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
		if operation.ID != response.ID {
			return fmt.Errorf("%w: file operation identity mismatch", ErrGuestProtocol)
		}
		switch operation.Status {
		case "queued", "running":
			continue
		case "completed":
			cancelRequired = false
			return nil
		case "failed":
			cancelRequired = false
			return fmt.Errorf("sysbox guest file operation failed: %s", safeMessage(operation.Error, e.token))
		case "cancelled":
			cancelRequired = false
			return fmt.Errorf("sysbox guest file operation cancelled: %s", safeMessage(operation.Error, e.token))
		default:
			return fmt.Errorf("%w: unknown file operation status", ErrGuestProtocol)
		}
	}
	return ErrGuestPollLimit
}

type guestFileOperation struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	Error  string `json:"error"`
}

type guestExecution struct {
	ID          string `json:"id"`
	Status      string `json:"status"`
	ResultClass string `json:"result_class"`
	Error       string `json:"error"`
	Result      struct {
		ExitCode  int    `json:"exit_code"`
		Stdout    string `json:"stdout"`
		Stderr    string `json:"stderr"`
		Encoding  string `json:"encoding"`
		Truncated bool   `json:"truncated"`
	} `json:"result"`
}

func decodeGuestResult(execution guestExecution) (GuestExecResult, error) {
	if execution.Result.Encoding != "base64" {
		return GuestExecResult{}, fmt.Errorf("%w: unsupported output encoding", ErrGuestProtocol)
	}
	stdout, err := base64.StdEncoding.DecodeString(execution.Result.Stdout)
	if err != nil {
		return GuestExecResult{}, fmt.Errorf("%w: invalid stdout", ErrGuestProtocol)
	}
	stderr, err := base64.StdEncoding.DecodeString(execution.Result.Stderr)
	if err != nil {
		return GuestExecResult{}, fmt.Errorf("%w: invalid stderr", ErrGuestProtocol)
	}
	return GuestExecResult{Status: GuestCompleted, ExitCode: execution.Result.ExitCode, Stdout: stdout, Stderr: stderr, Truncated: execution.Result.Truncated}, nil
}

func (e *GuestExecutor) cancelExecution(id string) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = e.jsonRequest(ctx, http.MethodPost, "/v1/executions/"+url.PathEscape(id)+"/cancel", nil, nil)
}

func (e *GuestExecutor) cancelFileOperation(id string) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = e.jsonRequest(ctx, http.MethodPost, "/v1/file-operations/"+url.PathEscape(id)+"/cancel", nil, nil)
}

func validCoordinate(value string) bool {
	return value != "" && !strings.ContainsRune(value, 0)
}

func waitForPoll(ctx context.Context, interval time.Duration) error {
	timer := time.NewTimer(interval)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (e *GuestExecutor) jsonRequest(ctx context.Context, method, path string, input, output any) error {
	var body io.Reader
	if input != nil {
		data, err := json.Marshal(input)
		if err != nil {
			return fmt.Errorf("%w: encode request", ErrGuestProtocol)
		}
		body = bytes.NewReader(data)
	}
	headers := http.Header{"Accept": {"application/json"}}
	if input != nil {
		headers.Set("Content-Type", "application/json")
	}
	return e.request(ctx, method, path, body, headers, output)
}

func (e *GuestExecutor) request(ctx context.Context, method, path string, body io.Reader, headers http.Header, output any) error {
	target := *e.base
	pathPart, rawQuery, _ := strings.Cut(path, "?")
	basePath := strings.TrimRight(e.base.EscapedPath(), "/")
	target.RawPath = basePath + pathPart
	decodedPath, err := url.PathUnescape(target.RawPath)
	if err != nil {
		return ErrGuestProtocol
	}
	target.Path, target.RawQuery = decodedPath, rawQuery
	req, err := http.NewRequestWithContext(ctx, method, target.String(), body)
	if err != nil {
		return fmt.Errorf("%w: build request", ErrGuestProtocol)
	}
	for key, values := range headers {
		for _, value := range values {
			req.Header.Add(key, value)
		}
	}
	req.Header.Set("Authorization", "Bearer "+e.token)
	req.Header.Set("X-Sysbox-Roles", "admin")
	resp, err := e.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// The cause distinguishes DNS failure, connection refused, TLS error and
		// client timeout, which are the four things an operator needs to tell
		// apart. safeMessage redacts the bearer token defensively.
		return fmt.Errorf("sysbox guest operation transport error: %s", safeMessage(err.Error(), e.token))
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxGuestResponseBytes+1))
	if err != nil {
		return fmt.Errorf("sysbox guest operation response read failed: %s", safeMessage(err.Error(), e.token))
	}
	if len(data) > maxGuestResponseBytes {
		return fmt.Errorf("%w: response exceeds %d bytes", ErrGuestProtocol, maxGuestResponseBytes)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("sysbox guest operation returned %d: %s", resp.StatusCode, safeMessage(string(data), e.token))
	}
	if output == nil {
		return nil
	}
	if len(data) == 0 || json.Unmarshal(data, output) != nil {
		return fmt.Errorf("%w: malformed JSON response", ErrGuestProtocol)
	}
	return nil
}

func safeMessage(message, token string) string {
	message = strings.TrimSpace(strings.ReplaceAll(message, token, "[REDACTED]"))
	if len(message) > 1024 {
		message = message[:1024]
	}
	if message == "" {
		return "no details"
	}
	return strconv.QuoteToASCII(message)
}
