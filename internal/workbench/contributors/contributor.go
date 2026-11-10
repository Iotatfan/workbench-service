package contributors

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

var ErrNotApproved = errors.New("contributor not whitelisted")
var ErrUnauthenticated = errors.New("authentication required")

type Contributor struct {
	ID           string `gorm:"type:uuid;primaryKey"`
	GitHubUserID string `gorm:"column:github_user_id"`
	GitHubLogin  string `gorm:"column:github_login"`
	Status       string
	VerifiedAt   time.Time
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

func (Contributor) TableName() string { return "workbench_contributors" }

type Principal struct {
	ID           string `json:"id"`
	GitHubUserID string `json:"githubUserId"`
	GitHubLogin  string `json:"githubLogin"`
}

var loginPattern = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]{0,37}[a-zA-Z0-9])?$`)

// PagesHostname derives authority only from an operator-approved GitHub login.
func PagesHostname(login string) (string, bool) {
	if !loginPattern.MatchString(login) {
		return "", false
	}
	return strings.ToLower(login) + ".github.io", true
}

type principalKey struct{}

func WithPrincipal(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, principalKey{}, p)
}
func FromContext(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(principalKey{}).(Principal)
	return p, ok && p.ID != "" && p.GitHubUserID != ""
}

type Repository interface {
	FindActive(context.Context, string) (Principal, error)
}

type SQLRepository struct{ db *gorm.DB }

func NewRepository(db *gorm.DB) *SQLRepository {
	return &SQLRepository{db: db.Session(&gorm.Session{Logger: logger.Default.LogMode(logger.Silent)})}
}

func (r *SQLRepository) FindActive(ctx context.Context, githubID string) (Principal, error) {
	return findActive(r.db.WithContext(ctx), "github_user_id = ? AND status = ?", githubID, "active")
}

// LockActive revalidates identity within the caller's creation transaction.
func LockActive(tx *gorm.DB, p Principal) (Principal, error) {
	if p.ID == "" || p.GitHubUserID == "" {
		return Principal{}, ErrUnauthenticated
	}
	current, err := findActive(tx.Clauses(clause.Locking{Strength: "UPDATE"}), "id = ? AND github_user_id = ? AND status = ?", p.ID, p.GitHubUserID, "active")
	if err != nil {
		return Principal{}, err
	}
	// A changed approval must not transfer an already-issued session's authority.
	if !strings.EqualFold(current.GitHubLogin, p.GitHubLogin) {
		return Principal{}, ErrNotApproved
	}
	return current, nil
}

func findActive(db *gorm.DB, condition string, args ...any) (Principal, error) {
	var row Contributor
	err := db.Where(condition, args...).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return Principal{}, ErrNotApproved
	}
	if err != nil {
		return Principal{}, fmt.Errorf("lookup workbench contributor: %w", err)
	}
	if _, valid := PagesHostname(row.GitHubLogin); !valid {
		return Principal{}, ErrNotApproved
	}
	return Principal{ID: row.ID, GitHubUserID: row.GitHubUserID, GitHubLogin: row.GitHubLogin}, nil
}
