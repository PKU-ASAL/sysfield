package scenario

import (
	"context"
	"io"
)

type ScenarioRepository interface {
	SaveRevision(context.Context, ScenarioRevision) error
	GetRevision(context.Context, string) (ScenarioRevision, error)
	FindRevisionByDigest(context.Context, string, string) (ScenarioRevision, error)
	ListScenarios(context.Context) ([]ScenarioRevision, error)
}

type BundleStore interface {
	Put(context.Context, io.Reader) (BundleDescriptor, error)
	Open(context.Context, BundleDescriptor) (io.ReadCloser, error)
}

type InitializationBundleValidator interface {
	ValidateInitializationBundle(manifest, playbook []byte, nodes []string) error
}

type ScenarioVerificationValidator interface {
	ValidateScenarioVerification(manifest []byte, nodes []string) error
}

type ObservationManifestValidator interface {
	ValidateObservationManifest(manifest []byte, nodes []string) error
}
