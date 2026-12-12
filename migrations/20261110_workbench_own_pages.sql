-- Reviewed upgrade: one contributor whitelist; no automatic approvals or attribution.
ALTER TABLE workbench_tools ADD COLUMN IF NOT EXISTS source_hostname text;
ALTER TABLE workbench_tools ADD COLUMN IF NOT EXISTS source_github_login text;

DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM information_schema.columns
               WHERE table_schema = current_schema() AND table_name = 'workbench_tools'
                 AND column_name = 'source_id') THEN
        UPDATE workbench_tools AS t
        SET source_hostname = s.approved_hostname,
            source_github_login = s.github_login,
            status = CASE WHEN s.status = 'revoked' THEN 'disabled' ELSE t.status END
        FROM workbench_github_sources AS s WHERE s.id = t.source_id;
    END IF;
END;
$$;

ALTER TABLE workbench_tools ALTER COLUMN source_hostname SET NOT NULL;
ALTER TABLE workbench_tools ALTER COLUMN source_github_login SET NOT NULL;
ALTER TABLE workbench_tools DROP COLUMN IF EXISTS source_id;
-- No CASCADE: unexpected dependencies must stop the upgrade for operator review.
DROP TABLE IF EXISTS workbench_github_sources;
DROP FUNCTION IF EXISTS workbench_guard_source_hostname();
