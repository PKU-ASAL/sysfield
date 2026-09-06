-- 004_access_lease_peer.sql
--
-- access_leases.gateway_lease_id is renamed to peer_id. The column holds the
-- WireGuard peer public key — the team's identity in the data plane — not a
-- gateway-owned lease id. The gateway is a swappable adapter
-- (docs/design/agent-native-and-access.md 第三节): CyberField's lease record
-- references the peer by its public key, which is exactly what
-- docs/architecture.md 第六节 already names the column.
--
-- Migrations only ever append (docs/architecture.md 第六节, 第八节): this file
-- is a new migration, not an edit to 001_init.sql.

ALTER TABLE access_leases RENAME COLUMN gateway_lease_id TO peer_id;
