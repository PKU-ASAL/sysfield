package client

import (
	"context"
	"encoding/json"
	"fmt"
	"net"

	"github.com/pku-asal/cyberfield/internal/domain/access"
)

type Health struct {
	Ready      bool   `json:"ready"`
	Interface  string `json:"interface"`
	Address    string `json:"address"`
	PublicKey  string `json:"public_key"`
	ListenPort int    `json:"listen_port"`
}

type request struct {
	Op        string                `json:"op"`
	Apply     *access.ApplyRequest  `json:"apply,omitempty"`
	LeaseID   string                `json:"lease_id,omitempty"`
	PublicKey string                `json:"public_key,omitempty"`
	Revoke    *access.RevokeRequest `json:"revoke,omitempty"`
}

type response struct {
	Operation *access.Operation `json:"operation,omitempty"`
	Health    *Health           `json:"health,omitempty"`
	Error     string            `json:"error,omitempty"`
}

type UnixClient struct{ Path string }

func (c UnixClient) Health(ctx context.Context) error {
	_, err := c.Readiness(ctx)
	return err
}

func (c UnixClient) Readiness(ctx context.Context) (Health, error) {
	resp, err := c.callResponse(ctx, request{Op: "health"})
	if err != nil {
		return Health{}, err
	}
	if resp.Health == nil || !resp.Health.Ready {
		return Health{}, access.ErrHelperUnavailable
	}
	return *resp.Health, nil
}

func (c UnixClient) Apply(ctx context.Context, value access.ApplyRequest) (access.Operation, error) {
	return c.call(ctx, request{Op: "apply", Apply: &value})
}

func (c UnixClient) Observe(ctx context.Context, id string) (access.Operation, error) {
	return c.call(ctx, request{Op: "observe", LeaseID: id})
}

func (c UnixClient) Revoke(ctx context.Context, value access.RevokeRequest) (access.Operation, error) {
	return c.call(ctx, request{Op: "revoke", Revoke: &value})
}

func (c UnixClient) call(ctx context.Context, req request) (access.Operation, error) {
	resp, err := c.callResponse(ctx, req)
	if err != nil {
		return access.Operation{}, err
	}
	if resp.Operation == nil {
		return access.Operation{}, access.ErrHelperUnavailable
	}
	return *resp.Operation, nil
}

func (c UnixClient) callResponse(ctx context.Context, req request) (response, error) {
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", c.Path)
	if err != nil {
		return response{}, err
	}
	defer conn.Close()
	if deadline, ok := ctx.Deadline(); ok {
		if err := conn.SetDeadline(deadline); err != nil {
			return response{}, err
		}
	}
	if err := json.NewEncoder(conn).Encode(req); err != nil {
		return response{}, err
	}
	var resp response
	if err := json.NewDecoder(conn).Decode(&resp); err != nil {
		return response{}, err
	}
	if resp.Error != "" {
		return response{}, fmt.Errorf("helper: %s", resp.Error)
	}
	return resp, nil
}

var _ access.Helper = UnixClient{}
