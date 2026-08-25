package sandbox

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestDomainEventCopiesPayload(t *testing.T) {
	payload := []byte(`{"sandbox_id":"box-a"}`)
	event := NewDomainEvent("event-1", EventSandboxReady, "box-a", "sandbox", time.Now(), payload)
	payload[0] = 'X'
	require.JSONEq(t, `{"sandbox_id":"box-a"}`, string(event.Payload()))

	returned := event.Payload()
	returned[0] = 'Y'
	require.JSONEq(t, `{"sandbox_id":"box-a"}`, string(event.Payload()))
}
