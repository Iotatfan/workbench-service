// Package migrations holds explicit, rerunnable schema changes used by cmd/migrate.
package migrations

import (
	"context"
	_ "embed"
	"fmt"

	"gorm.io/gorm"
)

//go:embed 20261109_workbench_sources_and_tools.sql
var workbenchSchema string

//go:embed 20261110_workbench_contributors.sql
var contributorSchema string

//go:embed 20261110_workbench_own_pages.sql
var ownPagesSchema string

//go:embed 20261208_workbench_source_host_approvals.sql
var sourceHostApprovalsSchema string

//go:embed 20261211_workbench_wildcard_host_approvals.sql
var wildcardHostApprovalsSchema string

func Workbench(ctx context.Context, db *gorm.DB) error {
	if err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SELECT pg_advisory_xact_lock(hashtext('workbench:migrations'))").Error; err != nil {
			return err
		}
		var consolidated bool
		if err := tx.Raw(`SELECT EXISTS (SELECT 1 FROM information_schema.columns
            WHERE table_schema = current_schema() AND table_name = 'workbench_tools'
            AND column_name = 'source_hostname')`).Scan(&consolidated).Error; err != nil {
			return err
		}
		// Legacy scripts reference source_id and must not be replayed after consolidation.
		if !consolidated {
			if err := tx.Exec(workbenchSchema).Error; err != nil {
				return err
			}
			if err := tx.Exec(contributorSchema).Error; err != nil {
				return err
			}
		}
		if err := tx.Exec(ownPagesSchema).Error; err != nil {
			return err
		}
		if err := tx.Exec(sourceHostApprovalsSchema).Error; err != nil {
			return err
		}
		return tx.Exec(wildcardHostApprovalsSchema).Error
	}); err != nil {
		return fmt.Errorf("migrate workbench: %w", err)
	}
	return nil
}
