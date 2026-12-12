-- Operators approve an exact external hostname for a specific contributor.
CREATE TABLE IF NOT EXISTS workbench_source_host_approvals (
    contributor_id uuid NOT NULL REFERENCES workbench_contributors(id) ON DELETE RESTRICT,
    hostname text COLLATE "C" NOT NULL,
    status text NOT NULL CHECK (status IN ('active', 'revoked')),
    verified_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    PRIMARY KEY (contributor_id, hostname),
    CONSTRAINT workbench_source_host_approvals_hostname_check CHECK (
        char_length(hostname) <= 253
        AND hostname ~ '^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?[.])+[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$'
        -- Browsers treat a numeric final label as an IPv4 address candidate.
        AND hostname !~ '[.]([0-9]+|0x[0-9a-f]*)$'
        AND hostname !~ '(^|[.])github[.]io$'
    )
);
