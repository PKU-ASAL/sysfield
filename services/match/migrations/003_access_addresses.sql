-- Upgrade during a maintenance window, after old leases are fully revoked.
DO $$ BEGIN
 IF EXISTS (SELECT 1 FROM access_leases WHERE deregistered_at IS NULL) THEN
  RAISE EXCEPTION 'revoke all legacy access leases and confirm deregistration with the previous control plane before this upgrade';
 END IF;
END $$;
ALTER TABLE access_leases ADD COLUMN tunnel_ip inet,
 ADD COLUMN generation integer,
 ADD COLUMN destination_cidrs text[];
ALTER TABLE access_leases ADD CONSTRAINT access_lease_address_check CHECK (
 (tunnel_ip IS NULL AND deregistered_at IS NOT NULL) OR
 (tunnel_ip IS NOT NULL AND family(tunnel_ip)=4 AND masklen(tunnel_ip)=32
 AND tunnel_ip >= inet '100.64.0.2' AND tunnel_ip <= inet '100.64.0.254'
 AND generation IS NOT NULL AND generation >= 0
 AND destination_cidrs IS NOT NULL AND cardinality(destination_cidrs)>0)
);
CREATE UNIQUE INDEX access_lease_live_address ON access_leases(tunnel_ip) WHERE deregistered_at IS NULL;
CREATE UNIQUE INDEX access_lease_live_peer ON access_leases(peer_id) WHERE deregistered_at IS NULL;
-- Cached packages cannot encode the new address/authorization contract.
DELETE FROM provisioned_packages;
