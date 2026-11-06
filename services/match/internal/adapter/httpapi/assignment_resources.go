package httpapi

import (
	"errors"
	"net/http"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/query"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/resourceusage"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
)

// Explicit projection: raw provider observations may contain host paths, PIDs
// and configuration. This admin response exposes only identity and addresses.
type assignmentResource struct {
	Resource   string   `json:"resource"`
	Name       string   `json:"name"`
	Provider   string   `json:"provider"`
	ExternalID string   `json:"external_id"`
	Status     string   `json:"status"`
	Health     string   `json:"health"`
	Addresses  []string `json:"addresses"`
}

func resourceView(resources []resourceusage.Resource, status *campaign.TopologyStatus) []assignmentResource {
	out := make([]assignmentResource, 0)
	for _, resource := range resources {
		if resource.Type != "node" {
			continue
		}
		node := assignmentResource{Resource: resource.Resource, Name: resource.Name,
			Provider: resource.Provider, ExternalID: resource.ExternalID,
			Status: "pending", Health: resource.Status, Addresses: []string{}}
		if resource.ExternalID != "" {
			node.Status = "running"
		}
		if status != nil {
			for _, observed := range status.Nodes {
				if observed.Name == resource.Name && observed.Address != "" {
					node.Addresses = append(node.Addresses, observed.Address)
				}
			}
			switch status.Phase {
			case campaign.PhaseDestroying:
				node.Status = "destroying"
			case campaign.PhaseGone, campaign.PhaseDestroyed:
				node.Status = "destroyed"
			case campaign.PhaseFailed:
				node.Status = "failed"
			default:
				if status.IsReady() && resource.ExternalID != "" && resource.Status == "healthy" {
					node.Status = "ready"
				}
			}
		}
		out = append(out, node)
	}
	return out
}

func (s *Server) handleAssignmentResources(w http.ResponseWriter, r *http.Request) {
	row, err := s.assignments.GetAssignment(r.Context(), r.PathValue("assignment_id"))
	if errors.Is(err, query.ErrNotFound) {
		writeError(w, http.StatusNotFound, errors.New("assignment not found"))
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, errors.New("cannot read assignment"))
		return
	}
	a := row.Assignment
	name, err := a.TopologyForGeneration(a.Generation)
	if err != nil {
		writeError(w, http.StatusInternalServerError, errors.New("invalid assignment topology"))
		return
	}
	status, err := s.observer.Observe(r.Context(), name)
	if err != nil {
		writeError(w, http.StatusBadGateway, errors.New("cannot observe topology"))
		return
	}
	if status == nil && a.Outcome != nil && *a.Outcome == campaign.OutcomeReady {
		// A previously ready assignment with no observable topology is not
		// evidence of successful cleanup. Keep this separate from pending or
		// archived assignments, for which an absent topology is expected.
		writeError(w, http.StatusBadGateway, errors.New("ready topology unavailable"))
		return
	}
	resources := []resourceusage.Resource{}
	if status != nil {
		resources, err = s.inventory.Resources(r.Context(), name)
		if err != nil {
			// A failed read must not be represented as successful cleanup.
			writeError(w, http.StatusBadGateway, errors.New("resource inventory unavailable"))
			return
		}
	}
	if status != nil && status.Phase == campaign.PhaseReady && status.IsReady() && !readyInventoryComplete(resources, status) {
		writeError(w, http.StatusBadGateway, errors.New("ready topology resource inventory incomplete"))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"assignment_id": a.ID, "topology_name": name,
		"nodes": resourceView(resources, status),
	})
}

func readyInventoryComplete(resources []resourceusage.Resource, status *campaign.TopologyStatus) bool {
	nodes := make(map[string]bool)
	for _, resource := range resources {
		if resource.Type != "node" {
			continue
		}
		if nodes[resource.Name] || resource.ExternalID == "" || resource.Status != "healthy" {
			return false
		}
		nodes[resource.Name] = true
	}
	for _, node := range status.Nodes {
		if !nodes[node.Name] {
			return false
		}
	}
	return true
}
