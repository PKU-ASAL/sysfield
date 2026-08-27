package initialization

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/pku-asal/cyberfield/internal/domain/scenario"
	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
)

type memoryStore struct {
	revisions map[string]scenario.ScenarioRevision
	sandboxes map[string]sandbox.Sandbox
}

func (m *memoryStore) SaveRevision(_ context.Context, revision scenario.ScenarioRevision) error {
	if m.revisions == nil {
		m.revisions = make(map[string]scenario.ScenarioRevision)
	}
	m.revisions[revision.ID] = revision
	return nil
}

func (m *memoryStore) GetRevision(_ context.Context, id string) (scenario.ScenarioRevision, error) {
	revision, ok := m.revisions[id]
	if !ok {
		return scenario.ScenarioRevision{}, scenario.ErrNotFound
	}
	return revision, nil
}

func (m *memoryStore) FindRevisionByDigest(context.Context, string, string) (scenario.ScenarioRevision, error) {
	return scenario.ScenarioRevision{}, scenario.ErrNotFound
}

func (m *memoryStore) ListScenarios(context.Context) ([]scenario.ScenarioRevision, error) { return nil, nil }


func (m *memoryStore) CreateSandboxes(_ context.Context, boxes []sandbox.Sandbox) error {
	if m.sandboxes == nil {
		m.sandboxes = make(map[string]sandbox.Sandbox)
	}
	for _, box := range boxes {
		m.sandboxes[box.ID()] = box
	}
	return nil
}

func (m *memoryStore) GetSandbox(_ context.Context, id string) (sandbox.Sandbox, error) {
	box, ok := m.sandboxes[id]
	if !ok {
		return sandbox.Sandbox{}, sandbox.ErrNotFound
	}
	return box, nil
}

func (m *memoryStore) ListSandboxes(context.Context) ([]sandbox.Sandbox, error) { return nil, nil }

func (m *memoryStore) UpdateSandbox(_ context.Context, box sandbox.Sandbox, expected int64) error {
	current, ok := m.sandboxes[box.ID()]
	if !ok {
		return sandbox.ErrNotFound
	}
	if current.Version() != expected {
		return sandbox.ErrConflict
	}
	m.sandboxes[box.ID()] = box
	return nil
}

type workflowMemoryStore struct {
	memoryStore
	events          []sandbox.EventType
	intents         []sandbox.JobIntent
	initializations map[string]Initialization
	generated       map[string]GeneratedValueInstance
	completeCalls   int
	failCalls       int
	handoffCalls    int
}

func (m *workflowMemoryStore) UpdateSandboxWithEvent(ctx context.Context, box sandbox.Sandbox, expected int64, event sandbox.EventType, payload []byte) error {
	if !json.Valid(payload) {
		return errors.New("invalid payload")
	}
	if err := m.UpdateSandbox(ctx, box, expected); err != nil {
		return err
	}
	m.events = append(m.events, event)
	return nil
}

func (m *workflowMemoryStore) UpdateSandboxWithEventAndJobIntent(ctx context.Context, box sandbox.Sandbox, expected int64, event sandbox.EventType, payload []byte, intent sandbox.JobIntent) error {
	if intent.Key == "" || intent.Type == "" || !json.Valid(intent.Payload) {
		return errors.New("invalid job intent")
	}
	if err := m.UpdateSandboxWithEvent(ctx, box, expected, event, payload); err != nil {
		return err
	}
	m.intents = append(m.intents, intent)
	return nil
}

func (m *workflowMemoryStore) CompleteInitialization(ctx context.Context, initialization Initialization, expectedInitialization int64, box sandbox.Sandbox, expectedSandbox int64, keys []string, event sandbox.EventType, payload []byte) error {
	m.completeCalls++
	if initialization.Version == expectedInitialization {
		current, err := m.GetInitialization(ctx, initialization.SandboxID, initialization.Generation)
		if err != nil || current.Version != expectedInitialization || current.State != InitializationVerified {
			return sandbox.ErrConflict
		}
	} else if err := m.UpdateInitialization(ctx, initialization, expectedInitialization); err != nil {
		return err
	}
	for _, definitionKey := range keys {
		key := fmt.Sprintf("%s/%d/%s", box.ID(), box.Generation(), definitionKey)
		value, ok := m.generated[key]
		if !ok || value.State != GeneratedValueActive {
			return sandbox.ErrConflict
		}
		value.State = GeneratedValueVerified
		m.generated[key] = value
	}
	return m.UpdateSandboxWithEvent(ctx, box, expectedSandbox, event, payload)
}

func (m *workflowMemoryStore) FailInitialization(ctx context.Context, initialization Initialization, expectedInitialization int64, box sandbox.Sandbox, expectedSandbox int64, event sandbox.EventType, payload []byte) error {
	m.failCalls++
	if err := m.UpdateInitialization(ctx, initialization, expectedInitialization); err != nil {
		return err
	}
	return m.UpdateSandboxWithEvent(ctx, box, expectedSandbox, event, payload)
}

func (m *workflowMemoryStore) HandoffInitialization(ctx context.Context, initialization Initialization, expectedInitialization int64, box sandbox.Sandbox, expectedSandbox int64, event sandbox.EventType, payload []byte, intent sandbox.JobIntent) error {
	m.handoffCalls++
	if err := m.UpdateInitialization(ctx, initialization, expectedInitialization); err != nil {
		return err
	}
	return m.UpdateSandboxWithEventAndJobIntent(ctx, box, expectedSandbox, event, payload, intent)
}
