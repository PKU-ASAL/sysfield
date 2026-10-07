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

func inspectContainer(ctx context.Context, client *http.Client, base, id string) (string, string, error) {
	if len(id) < 12 || len(id) > 64 || !isHex(id) {
		return "", "", fmt.Errorf("invalid Docker identity")
	}
	req, err := http.NewRequestWithContext(ctx, "GET", strings.TrimRight(base, "/")+"/containers/"+id+"/json", nil)
	if err != nil {
		return "", "", err
	}
	response, err := client.Do(req)
	if err != nil {
		return "", "", fmt.Errorf("Docker ownership lookup unavailable")
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNotFound {
		return "", "", nil
	}
	if response.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("Docker ownership lookup status %d", response.StatusCode)
	}
	var container struct {
		ID     string `json:"Id"`
		Config struct {
			Labels map[string]string `json:"Labels"`
		} `json:"Config"`
	}
	if err = json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&container); err != nil {
		return "", "", fmt.Errorf("invalid Docker ownership response")
	}
	if len(container.ID) != 64 || !isHex(container.ID) || !strings.HasPrefix(container.ID, id) {
		return "", "", fmt.Errorf("Docker identity mismatch")
	}
	return container.ID, container.Config.Labels["sysbox.topology"], nil
}
func dockerTopology(id string) (string, error) {
	_, topology, err := inspectContainer(context.Background(), dockerHTTP, "http://docker", id)
	return topology, err
}
