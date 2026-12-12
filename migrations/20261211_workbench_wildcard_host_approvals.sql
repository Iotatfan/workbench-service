-- Allow operators to store a single leading wildcard label in an approval.
DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_catalog.pg_constraint
        WHERE conrelid = 'workbench_source_host_approvals'::regclass
          AND conname = 'workbench_source_host_approvals_host_pattern_check'
    ) THEN
        ALTER TABLE workbench_source_host_approvals
            DROP CONSTRAINT workbench_source_host_approvals_hostname_check,
            ADD CONSTRAINT workbench_source_host_approvals_host_pattern_check CHECK (
                char_length(hostname) <= 253
                AND hostname ~ '^([*][.])?([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?[.])+[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$'
                AND hostname !~ '[.]([0-9]+|0x[0-9a-f]*)$'
                AND hostname !~ '(^|[.])github[.]io$'
            );
    END IF;
END;
$$;
