//go:build integration

package tools

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/iotatfan/workbench-service/internal/workbench/contributors"
	"gorm.io/gorm"
)

func grantSourceHost(t *testing.T, db *gorm.DB, contributorID, host string) {
	t.Helper()
	if err := db.Exec(`INSERT INTO workbench_source_host_approvals
		(contributor_id, hostname, status, verified_at, created_at, updated_at)
		VALUES (?, ?, 'active', now(), now(), now())`, contributorID, host).Error; err != nil {
		t.Fatal(err)
	}
}

func TestSQLRepositoryExternalSourceApproval(t *testing.T) {
	db := integrationDB(t)
	principal := approvedContributor(t, db)
	second := contributors.Contributor{
		ID: uuid.NewString(), GitHubUserID: "43", GitHubLogin: "Other", Status: "active",
		VerifiedAt: time.Now(), CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}
	if err := db.Create(&second).Error; err != nil {
		t.Fatal(err)
	}
	other := contributors.Principal{ID: second.ID, GitHubUserID: second.GitHubUserID, GitHubLogin: second.GitHubLogin}
	ctx := context.Background()
	repository := NewRepository(db)
	service := NewService(repository)
	const host = "tools.example.com"
	input := Input{Name: "Tool", URL: "HTTPS://Tools.Example.COM:443/a/../tool/", Category: "Dev"}
	if _, err := service.Create(ctx, principal, input); !errors.Is(err, ErrSourceNotWhitelisted) {
		t.Fatalf("missing approval returned %v", err)
	}
	grantSourceHost(t, db, principal.ID, host)

	for _, unapprovedURL := range []string{
		"https://child.tools.example.com/tool/",
		"https://tools.example.com.evil.test/tool/",
	} {
		unapproved := input
		unapproved.URL = unapprovedURL
		if _, err := service.Create(ctx, principal, unapproved); !errors.Is(err, ErrSourceNotWhitelisted) {
			t.Fatalf("unexpected approval for %s: %v", unapprovedURL, err)
		}
		if _, err := repository.Create(ctx, principal, unapproved, host); !errors.Is(err, ErrSourceNotWhitelisted) {
			t.Fatalf("repository accepted mismatched hostname: %v", err)
		}
	}

	created, err := service.Create(ctx, principal, input)
	if err != nil {
		t.Fatal(err)
	}
	if created.URL != "https://tools.example.com/tool/" || created.GitHubLogin != principal.GitHubLogin {
		t.Fatalf("unexpected published tool: %+v", created)
	}
	var stored Tool
	if err := db.Take(&stored, "id = ?", created.ID).Error; err != nil {
		t.Fatal(err)
	}
	if stored.SourceHostname != host || stored.CreatedByContributorID == nil || *stored.CreatedByContributorID != principal.ID {
		t.Fatalf("unexpected persisted attribution: %+v", stored)
	}
	if _, err := service.Create(ctx, other, input); !errors.Is(err, ErrSourceNotWhitelisted) {
		t.Fatalf("cross-contributor submit returned %v", err)
	}
	var duplicate *DuplicateError
	if _, err := service.Create(ctx, principal, input); !errors.As(err, &duplicate) || duplicate.ToolID != created.ID {
		t.Fatalf("authorized duplicate returned %v", err)
	}

	if err := db.Exec(`UPDATE workbench_source_host_approvals SET status = 'revoked', updated_at = now()
		WHERE contributor_id = ? AND hostname = ?`, principal.ID, host).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := service.Create(ctx, principal, input); !errors.Is(err, ErrSourceNotWhitelisted) {
		t.Fatalf("revoked approval returned %v", err)
	}
	if err := db.Model(&contributors.Contributor{}).Where("id = ?", principal.ID).Update("github_login", "Renamed").Error; err != nil {
		t.Fatal(err)
	}
	items, err := repository.List(ctx)
	if err != nil || len(items) != 1 || items[0].ID != created.ID || items[0].URL != created.URL || items[0].GitHubLogin != principal.GitHubLogin {
		t.Fatalf("published snapshot changed: %+v %v", items, err)
	}
}

func TestSQLRepositoryWildcardSourceApproval(t *testing.T) {
	db := integrationDB(t)
	principal := approvedContributor(t, db)
	now := time.Now().UTC()
	second := contributors.Contributor{
		ID: uuid.NewString(), GitHubUserID: "43", GitHubLogin: "Other", Status: "active",
		VerifiedAt: now, CreatedAt: now, UpdatedAt: now,
	}
	if err := db.Create(&second).Error; err != nil {
		t.Fatal(err)
	}
	other := contributors.Principal{ID: second.ID, GitHubUserID: second.GitHubUserID, GitHubLogin: second.GitHubLogin}
	const pattern = "*.example.com"
	grantSourceHost(t, db, principal.ID, pattern)

	ctx := context.Background()
	repository := NewRepository(db)
	service := NewService(repository)
	submit := func(as contributors.Principal, url string) (Item, error) {
		return service.Create(ctx, as, Input{Name: "Tool", URL: url, Category: "Dev"})
	}
	for _, host := range []string{"example.com", "tools.not-example.com", "tools.example.com.evil.test"} {
		if _, err := submit(principal, "https://"+host+"/"); !errors.Is(err, ErrSourceNotWhitelisted) {
			t.Fatalf("unexpected approval for %s: %v", host, err)
		}
	}

	const directHost = "tools.example.com"
	const directURL = "https://" + directHost + "/tool/"
	const nestedURL = "https://nested.tools.example.com/tool/"
	if _, err := submit(other, directURL); !errors.Is(err, ErrSourceNotWhitelisted) {
		t.Fatalf("cross-contributor wildcard returned %v", err)
	}
	published := make(map[string]string)
	for _, test := range []struct{ inputURL, host, canonicalURL string }{
		{"HTTPS://Tools.Example.COM:443/a/../tool/", directHost, directURL},
		{nestedURL, "nested.tools.example.com", nestedURL},
	} {
		created, err := submit(principal, test.inputURL)
		if err != nil {
			t.Fatalf("submit %s: %v", test.inputURL, err)
		}
		if created.URL != test.canonicalURL || created.GitHubLogin != principal.GitHubLogin {
			t.Fatalf("unexpected published tool: %+v", created)
		}
		var stored Tool
		if err := db.Take(&stored, "id = ?", created.ID).Error; err != nil {
			t.Fatal(err)
		}
		if stored.SourceHostname != test.host || stored.CreatedByContributorID == nil || *stored.CreatedByContributorID != principal.ID {
			t.Fatalf("unexpected persisted attribution: %+v", stored)
		}
		published[created.URL] = created.ID
	}

	grantSourceHost(t, db, principal.ID, directHost)
	if err := db.Exec(`UPDATE workbench_source_host_approvals SET status = 'revoked', updated_at = now()
		WHERE contributor_id = ? AND hostname = ?`, principal.ID, pattern).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := submit(principal, nestedURL); !errors.Is(err, ErrSourceNotWhitelisted) {
		t.Fatalf("revoked wildcard should deny before duplicate lookup: %v", err)
	}
	var duplicate *DuplicateError
	if _, err := submit(principal, directURL); !errors.As(err, &duplicate) || duplicate.ToolID != published[directURL] {
		t.Fatalf("remaining exact approval should allow duplicate lookup: %v", err)
	}

	items, err := repository.List(ctx)
	if err != nil || len(items) != len(published) {
		t.Fatalf("unexpected catalog after revocation: %+v %v", items, err)
	}
	for _, item := range items {
		if item.ID != published[item.URL] || item.GitHubLogin != principal.GitHubLogin {
			t.Fatalf("unexpected published snapshot: %+v", item)
		}
	}
}

func TestSQLRepositoryCreationHoldsSourceApprovalLock(t *testing.T) {
	const host = "nested.tools.example.com"
	t.Run("exact", func(t *testing.T) {
		testCreationHoldsSourceApprovalLock(t, host, host)
	})
	t.Run("wildcard", func(t *testing.T) {
		testCreationHoldsSourceApprovalLock(t, host, "*.example.com")
	})
}

func testCreationHoldsSourceApprovalLock(t *testing.T, host, approval string) {
	t.Helper()
	db := integrationDB(t)
	principal := approvedContributor(t, db)
	grantSourceHost(t, db, principal.ID, approval)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	locked, release := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	defer unblock()
	if err := db.Callback().Create().Before("gorm:create").Register("test_pause_external_tool_insert", func(tx *gorm.DB) {
		if tx.Statement.Table == "workbench_tools" {
			close(locked)
			<-release
		}
	}); err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 1)
	go func() {
		_, err := NewService(NewRepository(db)).Create(ctx, principal, Input{Name: "Tool", Category: "Dev", URL: "https://" + host + "/"})
		result <- err
	}()
	select {
	case <-locked:
	case err := <-result:
		t.Fatalf("creation failed before inserting: %v", err)
	case <-ctx.Done():
		t.Fatal("creation did not reach the insert")
	}

	// A status update needs FOR NO KEY UPDATE, which conflicts with FOR SHARE.
	var lockedHost string
	err := db.WithContext(ctx).Raw(`SELECT hostname FROM workbench_source_host_approvals
		WHERE contributor_id = ? AND hostname = ? FOR NO KEY UPDATE NOWAIT`, principal.ID, approval).Row().Scan(&lockedHost)
	var databaseError interface{ SQLState() string }
	if !errors.As(err, &databaseError) || databaseError.SQLState() != "55P03" {
		t.Fatalf("revocation lock was not blocked: %v", err)
	}
	unblock()
	select {
	case err := <-result:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("creation did not complete")
	}
	if err := db.WithContext(ctx).Exec(`UPDATE workbench_source_host_approvals SET status = 'revoked', updated_at = now()
		WHERE contributor_id = ? AND hostname = ?`, principal.ID, approval).Error; err != nil {
		t.Fatal(err)
	}
}
