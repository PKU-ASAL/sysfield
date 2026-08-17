CREATE UNIQUE INDEX access_leases_live_client_address_unique
    ON access_leases (client_address)
    WHERE state IN ('requested','configuring','active','revoking','failed');
