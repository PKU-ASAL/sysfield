CREATE TABLE observation_local_representations (
    topology text NOT NULL,
    sequence bigint NOT NULL,
    encoding text NOT NULL CHECK (encoding='zstd-frames-v1'),
    file_name text NOT NULL,
    physical_bytes bigint NOT NULL CHECK (physical_bytes > 0),
    logical_sha256 text NOT NULL CHECK (logical_sha256 ~ '^[0-9a-f]{64}$'),
    verified_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (topology,sequence,encoding),
    FOREIGN KEY (topology,sequence) REFERENCES observation_segment_catalog(topology,sequence)
);
