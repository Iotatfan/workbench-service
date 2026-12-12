-- No sources are approved by default. Run through cmd/migrate or in a transaction.
CREATE TABLE IF NOT EXISTS workbench_github_sources (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    github_user_id text CHECK (github_user_id IS NULL OR github_user_id ~ '^[0-9]+$'),
    github_login text NOT NULL CHECK (char_length(github_login) BETWEEN 1 AND 39),
    approved_hostname text NOT NULL UNIQUE CHECK (
        approved_hostname ~ '^[a-z0-9]([a-z0-9-]{0,37}[a-z0-9])?\.github\.io$'
    ),
    status text NOT NULL CHECK (status IN ('active', 'revoked')),
    verified_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL
);

CREATE TABLE IF NOT EXISTS workbench_tools (
    id uuid PRIMARY KEY,
    source_id uuid NOT NULL REFERENCES workbench_github_sources(id) ON DELETE RESTRICT,
    name text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 100),
    description text NOT NULL DEFAULT '' CHECK (char_length(description) <= 1000),
    canonical_url text NOT NULL UNIQUE,
    category text NOT NULL CHECK (char_length(category) BETWEEN 1 AND 50),
    status text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'disabled')),
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_workbench_tools_source_id ON workbench_tools(source_id);
CREATE INDEX IF NOT EXISTS idx_workbench_tools_active_catalog ON workbench_tools(name COLLATE "C", id) WHERE status = 'active';

-- Creation locks the source row, so operator edits cannot race a new tool.
CREATE OR REPLACE FUNCTION workbench_guard_source_hostname() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.approved_hostname IS DISTINCT FROM OLD.approved_hostname
       AND EXISTS (SELECT 1 FROM workbench_tools WHERE source_id = OLD.id) THEN
        RAISE EXCEPTION 'cannot change a referenced workbench source hostname';
    END IF;
    RETURN NEW;
END;
$$;
DROP TRIGGER IF EXISTS workbench_source_hostname_immutable ON workbench_github_sources;
CREATE TRIGGER workbench_source_hostname_immutable BEFORE UPDATE OF approved_hostname
ON workbench_github_sources FOR EACH ROW EXECUTE FUNCTION workbench_guard_source_hostname();
