package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
)

type helperRequest struct {
	Op        string         `json:"op"`
	Apply     *ApplyRequest  `json:"apply,omitempty"`
	LeaseID   string         `json:"lease_id,omitempty"`
	PublicKey string         `json:"public_key,omitempty"`
	Revoke    *RevokeRequest `json:"revoke,omitempty"`
}
type helperResponse struct {
	Operation *Operation   `json:"operation,omitempty"`
	Health    *AgentHealth `json:"health,omitempty"`
	Error     string       `json:"error,omitempty"`
}

type AgentHealth struct {
	Ready      bool   `json:"ready"`
	Interface  string `json:"interface"`
	Address    string `json:"address"`
	PublicKey  string `json:"public_key"`
	ListenPort int    `json:"listen_port"`
}

type readinessHelper interface {
	Readiness(context.Context) (AgentHealth, error)
}

type UnixServerOptions struct {
	Mode os.FileMode
	GID  int
}

func ServeUnix(ctx context.Context, path string, helper Helper) error {
	return ServeUnixWithOptions(ctx, path, helper, UnixServerOptions{Mode: 0o660, GID: -1})
}

func ServeUnixWithOptions(ctx context.Context, path string, helper Helper, options UnixServerOptions) error {
	if path == "" || helper == nil {
		return ErrHelperUnavailable
	}
	_ = os.Remove(path)
	ln, err := net.Listen("unix", path)
	if err != nil {
		return err
	}
	mode := options.Mode
	if mode == 0 {
		mode = 0o660
	}
	if err := os.Chmod(path, mode); err != nil {
		ln.Close()
		return fmt.Errorf("set ingress socket mode: %w", err)
	}
	if options.GID >= 0 {
		if err := os.Chown(path, -1, options.GID); err != nil {
			ln.Close()
			return fmt.Errorf("set ingress socket group: %w", err)
		}
	}
	defer ln.Close()
	go func() { <-ctx.Done(); ln.Close() }()
	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		go serveUnixConn(ctx, conn, helper)
	}
}
func serveUnixConn(ctx context.Context, conn net.Conn, h Helper) {
	defer conn.Close()
	dec := json.NewDecoder(bufio.NewReader(conn))
	enc := json.NewEncoder(conn)
	var req helperRequest
	if err := dec.Decode(&req); err != nil {
		_ = enc.Encode(helperResponse{Error: err.Error()})
		return
	}
	var op Operation
	var health *AgentHealth
	var err error
	switch req.Op {
	case "health":
		readyHelper, ok := h.(readinessHelper)
		if !ok {
			err = ErrHelperUnavailable
		} else {
			state, readinessErr := readyHelper.Readiness(ctx)
			health, err = &state, readinessErr
		}
	case "apply":
		if req.Apply == nil {
			err = ErrInvalidRequest
		} else {
			op, err = h.Apply(ctx, *req.Apply)
		}
	case "observe":
		op, err = h.Observe(ctx, req.LeaseID)
	case "revoke":
		if req.Revoke == nil {
			err = ErrInvalidRequest
		} else {
			op, err = h.Revoke(ctx, *req.Revoke)
		}
	default:
		err = fmt.Errorf("unknown helper operation %q", req.Op)
	}
	resp := helperResponse{Operation: &op, Health: health}
	if req.Op == "health" {
		resp.Operation = nil
	}
	if err != nil {
		resp.Operation = nil
		resp.Error = err.Error()
	}
	_ = enc.Encode(resp)
}
