package ctfd

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"
)

// ScenarioScoring is the published scoring metadata, never flag plaintexts.
type ScenarioScoring struct {
	CampaignID, RevisionID, Name, Description, BridgeURL string
	Flags                                                []ScoringFlag
}
type ScoringFlag struct {
	Name  string
	Value int
}
type scoringWriteResponse struct {
	Success bool `json:"success"`
	Data    struct {
		ID int `json:"id"`
	} `json:"data"`
}
type scoringFlagList struct {
	Success bool `json:"success"`
	Data    []struct {
		Type    string `json:"type"`
		Content string `json:"content"`
	} `json:"data"`
}

// EnsureScenario creates missing challenges and their verification bridges.
// Existing challenge IDs and scores are preserved, including after partial failure.
// The client is shared by this server's build/open/download handlers; serialize
// read-before-create operations so concurrent downloads cannot create duplicates.
func (c *Client) EnsureScenario(ctx context.Context, s ScenarioScoring) (map[string]int, error) {
	c.syncMu.Lock()
	defer c.syncMu.Unlock()
	if s.CampaignID == "" || s.RevisionID == "" {
		return nil, fmt.Errorf("ctfd: scoring requires campaign and revision")
	}
	base, err := url.Parse(s.BridgeURL)
	if err != nil || base.Host == "" || (base.Scheme != "http" && base.Scheme != "https") {
		return nil, fmt.Errorf("ctfd: invalid scoring bridge URL")
	}
	var list challengeListResponse
	if err := c.adminGet(ctx, "/api/v1/challenges?view=admin", &list); err != nil {
		return nil, err
	}
	if !list.Success {
		return nil, fmt.Errorf("ctfd: list challenges returned success=false")
	}
	existing := map[string]int{}
	for _, ch := range list.Data {
		var single challengeResponse
		if err := c.adminGet(ctx, "/api/v1/challenges/"+strconv.Itoa(ch.ID), &single); err != nil {
			return nil, err
		}
		if !single.Success {
			return nil, fmt.Errorf("ctfd: read challenge %d returned success=false", ch.ID)
		}
		var info connectionInfo
		if json.Unmarshal([]byte(single.Data.ConnectionInfo), &info) != nil || info.CampaignID != s.CampaignID || info.ScenarioRevisionID != s.RevisionID {
			continue
		}
		flag := info.FlagName
		if flag == "" {
			_, flag, _ = strings.Cut(ch.Name, "/")
		}
		if flag != "" {
			existing[flag] = ch.ID
		}
	}
	result := map[string]int{}
	for _, flag := range s.Flags {
		if flag.Name == "" || flag.Value < 0 {
			return nil, fmt.Errorf("ctfd: invalid scoring flag")
		}
		id := existing[flag.Name]
		if id == 0 {
			info, _ := json.Marshal(connectionInfo{CampaignID: s.CampaignID, ScenarioRevisionID: s.RevisionID, FlagName: flag.Name})
			// Keep the first slash immediately before the flag for the access plugin.
			label := strings.ReplaceAll(s.Name, "/", "-")
			if label == "" {
				label = "scenario"
			}
			shortRevision := strings.TrimPrefix(s.RevisionID, "sha256:")
			if len(shortRevision) > 12 {
				shortRevision = shortRevision[:12]
			}
			suffix := ")/" + flag.Name
			prefix := "[" + strings.ReplaceAll(s.CampaignID, "/", "-") + "] " + label + " (" + strings.ReplaceAll(shortRevision, "/", "-")
			if utf8.RuneCountInString(prefix+suffix) > 80 {
				budget := 80 - utf8.RuneCountInString(suffix)
				if budget < 1 {
					return nil, fmt.Errorf("ctfd: scoring flag name is too long")
				}
				prefix = string([]rune(prefix)[:budget])
			}
			name := prefix + suffix
			payload := map[string]any{"name": name, "category": truncateRunes(s.CampaignID, 80), "description": s.Description, "connection_info": string(info), "type": "dynamic", "state": "visible", "initial": flag.Value, "minimum": max(1, flag.Value/10), "decay": 100, "function": "logarithmic"}
			if flag.Value == 0 {
				payload["type"] = "standard"
				payload["value"] = 0
				delete(payload, "initial")
				delete(payload, "minimum")
				delete(payload, "decay")
				delete(payload, "function")
			}
			var created scoringWriteResponse
			if err := c.adminPost(ctx, "/api/v1/challenges", payload, &created); err != nil {
				return nil, err
			}
			if !created.Success || created.Data.ID <= 0 {
				return nil, fmt.Errorf("ctfd: create challenge returned no id")
			}
			id = created.Data.ID
			existing[flag.Name] = id
		}
		bridge := *base
		bridge.Path = strings.TrimRight(bridge.Path, "/") + "/v1/ctfd/verify"
		query := bridge.Query()
		query.Set("scenario", s.RevisionID)
		query.Set("flag", flag.Name)
		bridge.RawQuery = query.Encode()
		var attached scoringFlagList
		if err := c.adminGet(ctx, "/api/v1/challenges/"+strconv.Itoa(id)+"/flags", &attached); err != nil {
			return nil, err
		}
		if !attached.Success {
			return nil, fmt.Errorf("ctfd: list challenge flags returned success=false")
		}
		found := false
		for _, f := range attached.Data {
			if f.Type == "cyberfield" && f.Content == bridge.String() {
				found = true
				break
			}
		}
		if !found {
			var created scoringWriteResponse
			if err := c.adminPost(ctx, "/api/v1/flags", map[string]any{"challenge_id": id, "type": "cyberfield", "content": bridge.String(), "data": ""}, &created); err != nil {
				return nil, err
			}
			if !created.Success || created.Data.ID <= 0 {
				return nil, fmt.Errorf("ctfd: create verification flag returned no id")
			}
		}
		result[flag.Name] = id
	}
	return result, nil
}

func truncateRunes(value string, max int) string {
	if max <= 0 {
		return ""
	}
	r := []rune(value)
	if len(r) > max {
		return string(r[:max])
	}
	return value
}
