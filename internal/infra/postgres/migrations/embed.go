package migrations

import _ "embed"

// Initial is the first CyberField database migration.
//
//go:embed 001_initial.sql
var Initial string

// ProviderInstanceKey adds provider-scoped stable instance identity.
//
//go:embed 002_provider_instance_key.sql
var ProviderInstanceKey string

// PersistenceContracts tightens provider identity and adds durable job intents.
//
//go:embed 003_persistence_contracts.sql
var PersistenceContracts string

// JobIntentClaimToken adds ownership fencing to durable dispatch claims.
//
//go:embed 004_job_intent_claim_token.sql
var JobIntentClaimToken string

// JobIntentFailure records terminal dispatch failures.
//
//go:embed 005_job_intent_failure.sql
var JobIntentFailure string

// ScenarioBundles adds optional immutable Bundle metadata to revisions.
//
//go:embed 006_scenario_bundles.sql
var ScenarioBundles string

// Initializations stores generation-scoped initialization metadata and value references.
//
//go:embed 007_initializations.sql
var Initializations string

// InitializationIntegrity strengthens initialization identity and value definitions.
//
//go:embed 008_initialization_integrity.sql
var InitializationIntegrity string

// SandboxInitializationLifecycle permits the initialization phases in the
// persisted Sandbox lifecycle.
//
//go:embed 009_sandbox_initialization_lifecycle.sql
var SandboxInitializationLifecycle string

// NetworkLeases stores generation-scoped Sandbox network reservations.
//
//go:embed 010_network_leases.sql
var NetworkLeases string

// SandboxDestroyLifecycle permits asynchronous destroy terminal states.
//
//go:embed 011_sandbox_destroy_lifecycle.sql
var SandboxDestroyLifecycle string

// AccessLeases stores generation-scoped WireGuard ingress leases.
//
//go:embed 012_access_leases.sql
var AccessLeases string

// AccessProfiles stores one-time profile delivery records without the token.
//
//go:embed 013_access_profiles.sql
var AccessProfiles string

// CompetitionConnections stores competition ownership and stable user connections.
//
//go:embed 014_competition_connections.sql
var CompetitionConnections string

// EncryptedAccessProfiles moves profile payloads to the encrypted SecretStore.
//
//go:embed 015_encrypted_access_profiles.sql
var EncryptedAccessProfiles string

// AccessClientAddressUniqueness prevents two live WireGuard peers from owning
// the same address while allowing addresses to be reused after revocation.
//
//go:embed 016_access_client_address_uniqueness.sql
var AccessClientAddressUniqueness string

// ConnectionOperations stores idempotent ownership of Connection access mutations.
//
//go:embed 017_connection_operations.sql
var ConnectionOperations string

// AccessProfileCleanups stores durable external-secret deletion work.
//
//go:embed 018_access_profile_cleanups.sql
var AccessProfileCleanups string

// CompetitionPilot stores the Competition lifecycle, immutable preparation
// matrix, atomic Assignments, Canary ownership, and submission idempotency.
//
//go:embed 019_competition_pilot.sql
var CompetitionPilot string

// ObservationSources stores bounded correlation and health metadata for
// external telemetry systems without ingesting their payloads.
//
//go:embed 020_observation_sources.sql
var ObservationSources string

// PilotRecovery owns every attempt-scoped Sandbox before its generic
// provision intent is visible and preserves an exhaustive cleanup target.
//
//go:embed 021_pilot_recovery.sql
var PilotRecovery string

// CompetitionRevisionSnapshot freezes the selected Revision when a Challenge
// becomes a Competition member.
//
//go:embed 023_competition_revision_snapshot.sql
var CompetitionRevisionSnapshot string

// PilotRecoveryCorrections backfills cleanup ownership for attempts whose
// Sandbox generation advanced during destroy before migration 021 ran.
//
//go:embed 022_pilot_recovery_corrections.sql
var PilotRecoveryCorrections string

// ReusableNetworkLeaseHistory retains generation-scoped release evidence while
// allowing cooled CIDRs to be assigned to another Sandbox.
//
//go:embed 024_reusable_network_lease_history.sql
var ReusableNetworkLeaseHistory string

// PreparationAbort adds the durable abort aggregate, request digest fencing,
// and operation-scoped cleanup target state.
//
//go:embed 025_preparation_abort.sql
var PreparationAbort string

// CompetitionMetadataRetention marks bounded Observation, Canary assignment,
// and Submission metadata when the owning Competition is archived.
//
//go:embed 026_competition_metadata_retention.sql
var CompetitionMetadataRetention string

// InfrastructureEvidence stores bounded, non-secret Sysbox evaluation
// snapshots collected by the privileged Worker for read-only API preflight.
//
//go:embed 027_infrastructure_evidence.sql
var InfrastructureEvidence string

// InfrastructureCPUPolicy records the physical CPU and explicit overcommit
// ratio used to derive effective admission capacity.
//
//go:embed 028_infrastructure_cpu_policy.sql
var InfrastructureCPUPolicy string

// CompetitionPreparationLanes freezes durable initialization concurrency per
// challenge so River can recover queue placement after a worker restart.
//
//go:embed 029_competition_preparation_lanes.sql
var CompetitionPreparationLanes string

// CompetitionEndRetention backfills the bounded retention deadline for
// Competitions ended before the End transaction persisted retain_until.
//
//go:embed 030_competition_end_retention.sql
var CompetitionEndRetention string
