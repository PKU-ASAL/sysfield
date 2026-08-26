package tetragon

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/pku-asal/cyberfield/internal/domain/observation"
)

type Status string

const (
	StatusReady       Status = "ready"
	StatusDegraded    Status = "degraded"
	StatusUnsupported Status = "unsupported"
)

type HealthStatus struct {
	Status       Status
	FailureClass string
}

type Client struct {
	Enabled   bool
	HealthURL string
	HTTP      *http.Client
}

func (c Client) Health(ctx context.Context) (HealthStatus, error) {
	if !c.Enabled {
		return HealthStatus{Status: StatusUnsupported}, nil
	}
	if c.HealthURL == "" {
		return HealthStatus{Status: StatusReady}, nil
	}
	httpClient := c.HTTP
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 2 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.HealthURL, nil)
	if err != nil {
		return HealthStatus{Status: StatusDegraded, FailureClass: "invalid_health_url"}, nil
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return HealthStatus{Status: StatusDegraded, FailureClass: "health_unreachable"}, nil
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return HealthStatus{Status: StatusDegraded, FailureClass: "health_unhealthy"}, nil
	}
	return HealthStatus{Status: StatusReady}, nil
}

func (c Client) ObservationHealth(ctx context.Context, sourceType observation.SourceType) (observation.Status, string, error) {
	if sourceType != observation.SourceTetragon {
		return observation.StatusUnsupported, "", nil
	}
	status, err := c.Health(ctx)
	if err != nil {
		return "", "", err
	}
	switch status.Status {
	case StatusReady:
		return observation.StatusReady, status.FailureClass, nil
	case StatusDegraded:
		return observation.StatusDegraded, status.FailureClass, nil
	default:
		return observation.StatusUnsupported, status.FailureClass, nil
	}
}

type Binding struct {
	CompetitionID, TeamID, ChallengeID, AssignmentID string
	SandboxID                                        string
	Generation                                       int64
}

func RenderExternalRef(template string, binding Binding) string {
	replacements := map[string]string{
		"{{ competition_id }}": binding.CompetitionID,
		"{{ team_id }}":        binding.TeamID,
		"{{ challenge_id }}":   binding.ChallengeID,
		"{{ assignment_id }}":  binding.AssignmentID,
		"{{ sandbox_id }}":     binding.SandboxID,
		"{{ generation }}":     strconv.FormatInt(binding.Generation, 10),
	}
	out := template
	for key, value := range replacements {
		out = strings.ReplaceAll(out, key, value)
	}
	return out
}
