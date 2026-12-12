package tools

import (
	"context"
	"errors"
	"fmt"
	"strings"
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
		// Revalidate the canonical URL before checking authority or duplicates.
		canonical, actualHost, err := sources.CanonicalURL(in.URL)
		if err != nil || canonical != in.URL || actualHost != host {
			return ErrSourceNotWhitelisted
		}
		if err := requireSourceApproval(tx, current, host); err != nil {
			return err
		}
		now := time.Now().UTC()
		tool := Tool{ID: uuid.NewString(), SourceHostname: host, SourceGitHubLogin: current.GitHubLogin, Name: in.Name, Description: in.Description, CanonicalURL: in.URL, Category: in.Category, Status: "active", CreatedAt: now, UpdatedAt: now}
		tool.CreatedByContributorID = &current.ID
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

func requireSourceApproval(tx *gorm.DB, contributor contributors.Principal, host string) error {
	if sources.IsGitHubPagesHost(host) {
		if expected, valid := contributors.PagesHostname(contributor.GitHubLogin); !valid || host != expected {
			return ErrSourceNotWhitelisted
		}
		return nil
	}

	// Hold the approval through commit so a revocation cannot race the insert.
	var approval struct{ Hostname string }
	err := tx.Table("workbench_source_host_approvals").Select("hostname").
		Where("contributor_id = ? AND hostname IN ? AND status = ?", contributor.ID, sourceApprovalKeys(host), "active").
		Clauses(clause.Locking{Strength: "SHARE"}).Take(&approval).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrSourceNotWhitelisted
	}
	if err != nil {
		return fmt.Errorf("lock workbench source host approval: %w", err)
	}
	return nil
}

// sourceApprovalKeys includes wildcards for proper parent domains of a canonical hostname.
func sourceApprovalKeys(host string) []string {
	keys := []string{host}
	// Stop before the final dot because a wildcard base needs at least two labels.
	lastDot := strings.LastIndexByte(host, '.')
	for i := 0; i < lastDot; i++ {
		if host[i] == '.' {
			keys = append(keys, "*"+host[i:])
		}
	}
	return keys
}
