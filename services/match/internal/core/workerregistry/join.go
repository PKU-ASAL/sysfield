package workerregistry

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// JoinSchema is the version of the record `sysfield worker init` writes on a worker host.
const JoinSchema = 1

// FromJoin reads a worker's join record into a pending entry. The record is the only thing an operator carries
// from a worker to the control plane; it holds tokens, so errors never quote it. Unknown fields are refused: a
// field this version does not understand must not be silently dropped.
func FromJoin(data []byte) (Entry, error) {
	var rec struct {
		Schema  int    `json:"schema"`
		Name    string `json:"name"`
		Runtime struct {
			URL   string `json:"url"`
			Token string `json:"token"`
		} `json:"sysbox"`
		Gateway struct {
			ID           string `json:"id"`
			URL          string `json:"url"`
			ControlToken string `json:"control_token"`
		} `json:"gateway"`
		Observation *struct {
			URL   string `json:"url"`
			Token string `json:"token"`
		} `json:"observation"`
		InventoryURL string `json:"inventory_url"`
		SLA          *struct {
			BlackboxURL string `json:"blackbox_url"`
		} `json:"sla"`
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&rec) != nil {
		return Entry{}, errors.New("the join record is not valid JSON of the expected shape")
	}
	if rec.Schema != JoinSchema {
		return Entry{}, fmt.Errorf("unsupported join record schema %d", rec.Schema)
	}
	e := Entry{Name: rec.Name, State: Pending, RuntimeURL: strings.TrimRight(rec.Runtime.URL, "/"), RuntimeToken: rec.Runtime.Token,
		GatewayID: rec.Gateway.ID, GatewayURL: strings.TrimRight(rec.Gateway.URL, "/"), GatewayToken: rec.Gateway.ControlToken, InventoryURL: rec.InventoryURL,
		Reason: "registered from a join record"}
	if rec.Observation != nil {
		e.ObservationURL, e.ObservationToken = strings.TrimRight(rec.Observation.URL, "/"), rec.Observation.Token
	}
	if rec.SLA != nil {
		if rec.SLA.BlackboxURL == "" {
			return Entry{}, errors.New("the join record's sla section needs a blackbox_url")
		}
		e.BlackboxURL = strings.TrimRight(rec.SLA.BlackboxURL, "/")
	}
	if err := e.Validate(); err != nil {
		return Entry{}, err
	}
	return e, nil
}
