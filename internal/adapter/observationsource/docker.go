package observationsource

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

var dockerHTTP = &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
	return (&net.Dialer{}).DialContext(ctx, "unix", "/var/run/docker.sock")
}}}

type inspectedContainer struct {
	ID     string `json:"Id"`
	Config struct {
		Labels map[string]string `json:"Labels"`
	} `json:"Config"`
	State struct {
		PID int `json:"Pid"`
	} `json:"State"`
}

func inspectContainer(ctx context.Context, client *http.Client, base, id string) (string, string, error) {
	value, err := inspectContainerDetails(ctx, client, base, id)
	return value.ID, value.Config.Labels["sysbox.topology"], err
}
func inspectContainerDetails(ctx context.Context, client *http.Client, base, id string) (inspectedContainer, error) {
	if len(id) < 12 || len(id) > 64 || !isHex(id) {
		return inspectedContainer{}, fmt.Errorf("invalid Docker identity")
	}
	req, err := http.NewRequestWithContext(ctx, "GET", strings.TrimRight(base, "/")+"/containers/"+id+"/json", nil)
	if err != nil {
		return inspectedContainer{}, err
	}
	response, err := client.Do(req)
	if err != nil {
		return inspectedContainer{}, fmt.Errorf("Docker ownership lookup unavailable")
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNotFound {
		return inspectedContainer{}, nil
	}
	if response.StatusCode != http.StatusOK {
		return inspectedContainer{}, fmt.Errorf("Docker ownership lookup status %d", response.StatusCode)
	}
	raw, readErr := io.ReadAll(io.LimitReader(response.Body, (1<<20)+1))
	if readErr != nil || len(raw) > 1<<20 {
		return inspectedContainer{}, fmt.Errorf("invalid Docker ownership response")
	}
	var envelope struct {
		Config *json.RawMessage `json:"Config"`
		State  *json.RawMessage `json:"State"`
	}
	if json.Unmarshal(raw, &envelope) != nil || envelope.Config == nil || envelope.State == nil {
		return inspectedContainer{}, fmt.Errorf("missing Docker ownership fields")
	}
	var config map[string]json.RawMessage
	if json.Unmarshal(*envelope.Config, &config) != nil {
		return inspectedContainer{}, fmt.Errorf("invalid Docker ownership config")
	}
	if _, present := config["Labels"]; !present {
		return inspectedContainer{}, fmt.Errorf("missing Docker ownership labels")
	}
	var container inspectedContainer
	if err = json.Unmarshal(raw, &container); err != nil {
		return inspectedContainer{}, fmt.Errorf("invalid Docker ownership response")
	}
	if len(container.ID) != 64 || !isHex(container.ID) || !strings.HasPrefix(container.ID, id) {
		return inspectedContainer{}, fmt.Errorf("Docker identity mismatch")
	}
	return container, nil
}
func dockerTopology(id string) (string, error) {
	_, topology, err := inspectContainer(context.Background(), dockerHTTP, "http://docker", id)
	return topology, err
}
