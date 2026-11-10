package sources

import (
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var ErrNotApproved = errors.New("source not whitelisted")

// Source is manually administered and never inferred from a contributor login.
type Source struct {
	ID               string  `gorm:"type:uuid;primaryKey"`
	GitHubUserID     *string `gorm:"column:github_user_id"`
	GitHubLogin      string  `gorm:"column:github_login"`
	ApprovedHostname string
	Status           string
	VerifiedAt       time.Time
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

func (Source) TableName() string { return "workbench_github_sources" }

func LockActive(tx *gorm.DB, host string) (Source, error) {
	var source Source
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("approved_hostname = ? AND status = ?", host, "active").Take(&source).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return Source{}, ErrNotApproved
	}
	if err != nil {
		return Source{}, fmt.Errorf("lock workbench source: %w", err)
	}
	return source, nil
}
