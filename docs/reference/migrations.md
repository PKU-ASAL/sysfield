---
title: 迁移表
description: 数据库迁移的编号、用途与升级约束。
---

# 迁移表

迁移文件在 `services/match/migrations/`，只追加，校验和固定，不能改写已发布的文件。升级与回滚步骤见[升级与回滚](../guides/upgrade.md)。下表“用途”取自文件开头的注释，细节以文件为准。

## 生产约束

迁移 041 到 044（重置放置提示、worker 登记表、残留确认、worker 的 Blackbox 地址）在 1120 联测关闭（2026-11-27 15:55 UTC）之前不得上生产。它们都是追加的，不改已有列的含义。

## 全部迁移

| 文件 | 用途 |
| --- | --- |
| `001_init.sql` | PostgreSQL database dump |
| `002_resource_identifiers.sql` | Resource identifiers are embedded in topology and Docker/Sysbox names. |
| `003_access_addresses.sql` | Upgrade during a maintenance window, after old leases are fully revoked. |
| `004_observation_references.sql` | Restrict uniqueness to collector-produced directory references. |
| `005_assignment_suspend.sql` | Teardown can outlive a cancelled controller request. Reactivation must finish |
| `006_assignment_intent.sql` | Business intent identity is distinct from projection/CAS version. A suspend |
| `007_assignment_runtime_operations.sql` |  |
| `008_apply_runtime_operations.sql` | Extend the independently deployable destroy journal without rewriting 007. |
| `009_generation_flag_instances.sql` | Clean test-state cutover: do not silently reinterpret deployed flags or replay |
| `010_matches_and_seats.sql` | Pairing conversion intentionally requires new test state; no silent orphan |
| `011_red_seat_awards.sql` | No historical score backfill or nullable recipient fallback. |
| `012_reset_requests.sql` |  |
| `013_reset_policy.sql` |  |
| `014_reset_approval.sql` | Requests created by the incomplete synchronous protocol cannot be safely |
| `015_match_groups.sql` | Match groups are the aggregate boundary for one team's multi-scenario run. |
| `016_match_pairing.sql` | Adversarial Matches are fixed red-blue pairings. Keep existing aggregate IDs |
| `017_match_aggregate_cleanup.sql` | Per-environment matches retain immutable finalized seats. The aggregate |
| `018_legacy_match_membership.sql` | Link historical finalized per-environment matches into explicit aggregate |
| `019_match_aggregate.sql` | This release starts from empty competition state. Published migrations stay |
| `020_user_approval.sql` |  |
| `021_archived_exports.sql` |  |
| `022_local_registration.sql` |  |
| `023_observation_retention.sql` |  |
| `024_observation_compression.sql` |  |
| `025_campaign_scenario_changes.sql` | Keep historical memberships and awards while changing playable participation. |
| `026_admin_environment_control.sql` | Admin locks are independent of contestant-selected inactivity. |
| `028_scenario_release.sql` | Release rules belong to retained campaign membership, not the removable catalog. |
| `029_unified_browser_auth.sql` |  |
| `030_submission_audit.sql` |  |
| `031_team_name_history.sql` |  |
| `032_topology_gateway_placement.sql` | Persist the public Sysbox placement together with Sysfield's configured |
| `033_locked_flag_scoring.sql` | Old campaigns keep fixed scores. Only the committed -> open transition may |
| `034_service_credential_audit.sql` | Preserve administrator reasons for cross-issuer service credential operations. |
| `035_adjusted_scores.sql` | B results are independent projections; no trigger or write dependency on A awards. |
| `036_objective_adjustments.sql` |  |
| `037_runtime_placements.sql` | Each execution host runs its own Sysbox, so the control plane decides and |
| `038_release_retries.sql` | A release intent whose run failed on its worker used to stay failed for |
| `039_runtime_error_class.sql` | The runtime now separates the behavior contract from the diagnostic value: |
| `040_reset_abandon.sql` | A reset may be abandoned after its old-generation cleanup cannot be proved. |
| `041_reset_placement_hint.sql` | An administrator may say where the next generation of an assignment goes when |
| `042_workers.sql` | The control plane's own record of which execution hosts exist. Before this, the registry was four environment |
| `043_residue.sql` | When the worker holding an old generation cannot be reached, release of that generation can never be proved… |
| `044_worker_blackbox.sql` | Where a worker's own Blackbox (the external service probe of the SLA page) listens, on its management address. |
