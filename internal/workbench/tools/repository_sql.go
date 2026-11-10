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
	var rows []Tool
	err := r.db.WithContext(ctx).Where("status = ?", "active").
		Order("name COLLATE \"C\", id").Find(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("list workbench tools: %w", err)
	}
	items := make([]Item, 0, len(rows))
	for _, row := range rows {
		canonical, host, err := sources.CanonicalURL(row.CanonicalURL)
		if err == nil && host == row.SourceHostname && canonical == row.CanonicalURL {
			items = append(items, item(row, row.SourceGitHubLogin))
		}
	}
	return items, nil
}

func (r *SQLRepository) Create(ctx context.Context, principal contributors.Principal, in Input, host string) (Item, error) {
	var result Item
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		current, err := contributors.LockActive(tx, principal)
		if err != nil {
			return err
		}
		// Revalidate the canonical URL and ownership using the locked row.
		canonical, actualHost, err := sources.CanonicalURL(in.URL)
		expected, valid := contributors.PagesHostname(current.GitHubLogin)
		if err != nil || canonical != in.URL || actualHost != host || !valid || host != expected {
			return ErrSourceNotWhitelisted
		}
		now := time.Now().UTC()
		tool := Tool{ID: uuid.NewString(), SourceHostname: host, SourceGitHubLogin: current.GitHubLogin, Name: in.Name, Description: in.Description, CanonicalURL: in.URL, Category: in.Category, Status: "active", CreatedAt: now, UpdatedAt: now}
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
		result = item(tool, current.GitHubLogin)
		return nil
	})
	return result, err
}
