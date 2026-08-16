package ingress

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
)

type helperRequest struct {
	Op        string        `json:"op"`
	Apply     *ApplyRequest `json:"apply,omitempty"`
	LeaseID   string        `json:"lease_id,omitempty"`
	PublicKey string        `json:"public_key,omitempty"`
}
type helperResponse struct {
	Operation *Operation `json:"operation,omitempty"`
	Error     string     `json:"error,omitempty"`
}

func ServeUnix(ctx context.Context, path string, helper Helper) error {
	if path == "" || helper == nil {
		return ErrHelperUnavailable
	}
	_ = os.Remove(path)
	ln, err := net.Listen("unix", path)
	if err != nil {
		return err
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
	var err error
	switch req.Op {
	case "apply":
		if req.Apply == nil {
			err = ErrInvalidProfile
		} else {
			op, err = h.Apply(ctx, *req.Apply)
		}
	case "observe":
		op, err = h.Observe(ctx, req.LeaseID)
	case "revoke":
		op, err = h.Revoke(ctx, req.LeaseID, req.PublicKey)
	default:
		err = fmt.Errorf("unknown helper operation %q", req.Op)
	}
	resp := helperResponse{Operation: &op}
	if err != nil {
		resp.Operation = nil
		resp.Error = err.Error()
	}
	_ = enc.Encode(resp)
}

type UnixClient struct{ Path string }

func (c UnixClient) call(ctx context.Context, req helperRequest) (Operation, error) {
	d := net.Dialer{}
	conn, err := d.DialContext(ctx, "unix", c.Path)
	if err != nil {
		return Operation{}, err
	}
	defer conn.Close()
	if err := json.NewEncoder(conn).Encode(req); err != nil {
		return Operation{}, err
	}
	var resp helperResponse
	if err := json.NewDecoder(conn).Decode(&resp); err != nil {
		return Operation{}, err
	}
	if resp.Error != "" {
		return Operation{}, fmt.Errorf("helper: %s", resp.Error)
	}
	if resp.Operation == nil {
		return Operation{}, ErrHelperUnavailable
	}
	return *resp.Operation, nil
}
func (c UnixClient) Apply(ctx context.Context, r ApplyRequest) (Operation, error) {
	return c.call(ctx, helperRequest{Op: "apply", Apply: &r})
}
func (c UnixClient) Observe(ctx context.Context, id string) (Operation, error) {
	return c.call(ctx, helperRequest{Op: "observe", LeaseID: id})
}
func (c UnixClient) Revoke(ctx context.Context, id, pub string) (Operation, error) {
	return c.call(ctx, helperRequest{Op: "revoke", LeaseID: id, PublicKey: pub})
}

var _ Helper = UnixClient{}
