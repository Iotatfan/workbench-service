package tools

import "time"

type Tool struct {
	ID                     string `gorm:"type:uuid;primaryKey"`
	SourceHostname         string
	SourceGitHubLogin      string  `gorm:"column:source_github_login"`
	CreatedByContributorID *string `gorm:"type:uuid"`
	Name                   string
	Description            string
	CanonicalURL           string
	Category               string
	Status                 string
	CreatedAt              time.Time
	UpdatedAt              time.Time
}

func (Tool) TableName() string { return "workbench_tools" }

type Input struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	URL         string `json:"url"`
	Category    string `json:"category"`
}

type Item struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	URL         string    `json:"url"`
	Category    string    `json:"category"`
	GitHubLogin string    `json:"githubLogin"`
	CreatedAt   time.Time `json:"createdAt"`
}

func item(t Tool, login string) Item {
	return Item{t.ID, t.Name, t.Description, t.CanonicalURL, t.Category, login, t.CreatedAt.UTC()}
}
