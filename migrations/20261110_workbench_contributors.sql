CREATE TABLE IF NOT EXISTS workbench_contributors (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    github_user_id text NOT NULL UNIQUE CHECK (github_user_id ~ '^[1-9][0-9]*$'),
    github_login text NOT NULL CHECK (char_length(github_login) BETWEEN 1 AND 39),
    status text NOT NULL CHECK (status IN ('active', 'revoked')),
    verified_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL
);

ALTER TABLE workbench_tools ADD COLUMN IF NOT EXISTS created_by_contributor_id uuid
    REFERENCES workbench_contributors(id) ON DELETE RESTRICT;
CREATE INDEX IF NOT EXISTS idx_workbench_tools_contributor ON workbench_tools(created_by_contributor_id);
