package reconcile

import (
	"context"
	"testing"
)

func TestDestroyRuntimeContractUsesBoundedOperationStates(t *testing.T) {
	var runtime DestroyRuntime = runtimeProbe{}
	receipt, err := runtime.SubmitDestroy(context.Background(), DestroyRequest{
		Topology: "cf-a", OperationKey: "destroy:cf-a:1",
	})
	if err != nil || receipt.ExternalRef == "" {
		t.Fatalf("SubmitDestroy() = %#v, %v", receipt, err)
	}
	observation, err := runtime.ObserveOperation(context.Background(), receipt.ExternalRef, "cf-a", "destroy:cf-a:1")
	if err != nil || observation.State != OperationStateRunning {
		t.Fatalf("ObserveOperation() = %#v, %v", observation, err)
	}
}

type runtimeProbe struct{}

func (runtimeProbe) SubmitDestroy(context.Context, DestroyRequest) (OperationReceipt, error) {
	return OperationReceipt{ExternalRef: "run-1"}, nil
}

func (runtimeProbe) ObserveOperation(context.Context, string, string, string) (OperationObservation, error) {
	return OperationObservation{ExternalRef: "run-1", State: OperationStateRunning}, nil
}
