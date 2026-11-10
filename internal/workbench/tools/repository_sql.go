package tools

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/iotatfan/workbench-service/internal/workbench/contributors"
	"github.com/iotatfan/workbench-service/internal/workbench/sources"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

type SQLRepository struct{ db *gorm.DB }

func NewRepository(db *gorm.DB) *SQLRepository {
	// Catalog inputs may contain sensitive query strings. Never log SQL values.
	return &SQLRepository{db: db.Session(&gorm.Session{Logger: logger.Default.LogMode(logger.Silent)})}
}

func (r *SQLRepository) List(ctx context.Context) ([]Item, error) {
	var rows []struct {
		Tool             `gorm:"embedded"`
		GitHubLogin      string `gorm:"column:github_login"`
		ApprovedHostname string
	}
	err := r.db.WithContext(ctx).Table("workbench_tools AS t").
		Select("t.*, s.github_login, s.approved_hostname").
		Joins("JOIN workbench_github_sources s ON s.id = t.source_id").
		Where("t.status = ? AND s.status = ?", "active", "active").
		Order("t.name COLLATE \"C\", t.id").Scan(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("list workbench tools: %w", err)
	}
	items := make([]Item, 0, len(rows))
	for _, row := range rows {
		canonical, host, err := sources.CanonicalURL(row.CanonicalURL)
		if err == nil && host == row.ApprovedHostname && canonical == row.CanonicalURL {
			items = append(items, item(row.Tool, row.GitHubLogin))
		}
	}
	return items, nil
}

func (r *SQLRepository) Create(ctx context.Context, principal contributors.Principal, in Input, host string) (Item, error) {
	var result Item
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := contributors.LockActive(tx, principal); err != nil {
			return err
		}
		source, err := sources.LockActive(tx, host)
		if err != nil {
			return err
		}
		now := time.Now().UTC()
		tool := Tool{ID: uuid.NewString(), SourceID: source.ID, Name: in.Name, Description: in.Description, CanonicalURL: in.URL, Category: in.Category, Status: "active", CreatedAt: now, UpdatedAt: now}
		tool.CreatedByContributorID = &principal.ID
		// ON CONFLICT keeps the transaction usable for the duplicate lookup.
		insert := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "canonical_url"}}, DoNothing: true}).Create(&tool)
		if insert.Error != nil {
			return fmt.Errorf("insert workbench tool: %w", insert.Error)
		}
		if insert.RowsAffected == 0 {
			var existing Tool
			if err := tx.Where("canonical_url = ?", in.URL).Take(&existing).Error; err != nil {
				return fmt.Errorf("find duplicate workbench tool: %w", err)
			}
			return &DuplicateError{ToolID: existing.ID}
		}
		result = item(tool, source.GitHubLogin)
		return nil
	})
	return result, err
}
