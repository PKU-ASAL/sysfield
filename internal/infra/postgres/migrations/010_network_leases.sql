CREATE TABLE network_leases (
    sandbox_id text NOT NULL REFERENCES sandboxes(id) ON DELETE RESTRICT,
    generation bigint NOT NULL CHECK (generation > 0),
    provider text NOT NULL CHECK (provider <> ''),
    address_space cidr NOT NULL,
    subnet_cidr cidr NOT NULL,
    state text NOT NULL CHECK (state IN ('active','cooling')),
    created_at timestamptz NOT NULL,
    released_at timestamptz,
    reusable_at timestamptz,
    PRIMARY KEY (sandbox_id, generation),
    UNIQUE (provider, address_space, subnet_cidr),
    CHECK (family(address_space) = 4),
    CHECK (family(subnet_cidr) = 4 AND masklen(subnet_cidr) = 24),
    CHECK (address_space >>= subnet_cidr),
    CHECK (
        (state = 'active' AND released_at IS NULL AND reusable_at IS NULL) OR
        (state = 'cooling' AND released_at IS NOT NULL AND reusable_at IS NOT NULL
            AND released_at >= created_at AND reusable_at > released_at)
    )
);
