package tools

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/iotatfan/workbench-service/internal/workbench/contributors"
	"github.com/iotatfan/workbench-service/internal/workbench/sources"
)

var (
	ErrInvalidInput         = errors.New("invalid tool input")
	ErrSourceNotWhitelisted = errors.New("URL hostname is not approved for this contributor")
)

type DuplicateError struct{ ToolID string }

func (e *DuplicateError) Error() string { return "tool already exists" }

type Repository interface {
	List(context.Context) ([]Item, error)
	Create(context.Context, contributors.Principal, Input, string) (Item, error)
}

type Service struct{ repository Repository }

func NewService(r Repository) *Service                      { return &Service{repository: r} }
func (s *Service) List(ctx context.Context) ([]Item, error) { return s.repository.List(ctx) }

func ValidateInput(in Input) (Input, string, error) {
	in.Name, in.Description = strings.TrimSpace(in.Name), strings.TrimSpace(in.Description)
	in.Category, in.URL = strings.TrimSpace(in.Category), strings.TrimSpace(in.URL)
	for _, field := range []struct {
		value    string
		min, max int
	}{
		{in.Name, 1, 100}, {in.Description, 0, 1000}, {in.Category, 1, 50}, {in.URL, 1, 2048},
	} {
		length := utf8.RuneCountInString(field.value)
		if !utf8.ValidString(field.value) || strings.ContainsRune(field.value, 0) || length < field.min || length > field.max {
			return Input{}, "", ErrInvalidInput
		}
	}
	canonical, host, err := sources.CanonicalURL(in.URL)
	if err != nil {
		return Input{}, "", ErrInvalidInput
	}
	in.URL = canonical
	return in, host, nil
}

func (s *Service) Create(ctx context.Context, principal contributors.Principal, in Input) (Item, error) {
	if principal.ID == "" || principal.GitHubUserID == "" {
		return Item{}, contributors.ErrUnauthenticated
	}
	validated, host, err := ValidateInput(in)
	if err != nil {
		return Item{}, err
	}
	if sources.IsGitHubPagesHost(host) {
		if expected, valid := contributors.PagesHostname(principal.GitHubLogin); !valid || host != expected {
			return Item{}, ErrSourceNotWhitelisted
		}
	}
	return s.repository.Create(ctx, principal, validated, host)
}
