// Package migrations holds explicit, additive schema changes used by cmd/migrate.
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

func Workbench(ctx context.Context, db *gorm.DB) error {
	if err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec(workbenchSchema).Error; err != nil {
			return err
		}
		return tx.Exec(contributorSchema).Error
	}); err != nil {
		return fmt.Errorf("migrate workbench: %w", err)
	}
	return nil
}
