//go:build integration

package tools

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/iotatfan/workbench-service/internal/workbench/contributors"
	"github.com/iotatfan/workbench-service/migrations"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Only explicitly supplied test infrastructure is used, never config.yml.
func approvedContributor(t *testing.T, db *gorm.DB) contributors.Principal {
	t.Helper()
	now := time.Now().UTC()
	row := contributors.Contributor{ID: uuid.NewString(), GitHubUserID: "42", GitHubLogin: "Owner", Status: "active", VerifiedAt: now, CreatedAt: now, UpdatedAt: now}
	if err := db.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
	return contributors.Principal{ID: row.ID, GitHubUserID: row.GitHubUserID, GitHubLogin: row.GitHubLogin}
}

func integrationDB(t *testing.T) *gorm.DB { return integrationSchema(t, true) }

func integrationSchema(t *testing.T, migrate bool) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("WORKBENCH_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("WORKBENCH_TEST_POSTGRES_DSN is not set")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal("connect to test PostgreSQL:", err)
	}
	schema := "workbench_test_" + uuid.New().String()[:8]
	if err := db.Exec("CREATE SCHEMA " + schema).Error; err != nil {
		t.Fatal(err)
	}
	// Pin search_path across pool connections through the startup option.
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Exec("DROP SCHEMA " + schema + " CASCADE").Error; err != nil {
			t.Error(err)
		}
		if err := sqlDB.Close(); err != nil {
			t.Error(err)
		}
	})
	scopedDSN := dsn + " search_path=" + schema
	// Tests use libpq keyword DSNs, documented in readme.md.
	scoped, err := gorm.Open(postgres.Open(scopedDSN), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal("connect to isolated schema:", err)
	}
	pool, err := scoped.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := pool.Close(); err != nil {
			t.Error(err)
		}
	})
	if migrate {
		if err := migrations.Workbench(context.Background(), scoped); err != nil {
			t.Fatal(err)
		}
		if err := migrations.Workbench(context.Background(), scoped); err != nil {
			t.Fatalf("migration not rerunnable: %v", err)
		}
	}
	return scoped
}

func TestSQLRepositoryCatalog(t *testing.T) {
	db := integrationDB(t)
	principal := approvedContributor(t, db)
	r := NewRepository(db)
	ctx := context.Background()
	in := Input{Name: "Tool", URL: "https://owner.github.io/tool/", Category: "Dev"}
	created, err := NewService(r).Create(ctx, principal, in)
	if err != nil {
		t.Fatal(err)
	}
	var persisted Tool
	if err := db.Where("id = ?", created.ID).Take(&persisted).Error; err != nil {
		t.Fatal(err)
	}
	if persisted.CreatedByContributorID == nil || *persisted.CreatedByContributorID != principal.ID {
		t.Fatal("missing creation attribution")
	}
	if _, err := NewService(r).Create(ctx, principal, in); err == nil {
		t.Fatal("duplicate accepted")
	} else {
		var duplicate *DuplicateError
		if !errors.As(err, &duplicate) || duplicate.ToolID != created.ID {
			t.Fatalf("bad duplicate: %v", err)
		}
	}
	// Independent repository instances read the same persisted catalog.
	items, err := NewRepository(db).List(ctx)
	if err != nil || len(items) != 1 || items[0].GitHubLogin != "Owner" {
		t.Fatalf("%+v %v", items, err)
	}
	if err := db.Model(&Tool{}).Where("id = ?", created.ID).Update("status", "disabled").Error; err != nil {
		t.Fatal(err)
	}
	items, err = r.List(ctx)
	if err != nil || len(items) != 0 {
		t.Fatalf("disabled tool visible: %v %v", items, err)
	}

	if _, err := NewService(r).Create(ctx, principal, Input{Name: "Unknown", Category: "Dev", URL: "https://unknown.github.io/"}); !errors.Is(err, ErrSourceNotWhitelisted) {
		t.Fatalf("unknown source returned %v", err)
	}
}

func TestSQLRepositoryOrderingAndStoredAuthority(t *testing.T) {
	db := integrationDB(t)
	principal := approvedContributor(t, db)
	r := NewRepository(db)
	ctx := context.Background()
	for _, in := range []Input{{Name: "Z", Category: "Dev", URL: "https://owner.github.io/z"}, {Name: "A", Category: "Dev", URL: "https://owner.github.io/b"}, {Name: "A", Category: "Dev", URL: "https://owner.github.io/a"}} {
		if _, err := NewService(r).Create(ctx, principal, in); err != nil {
			t.Fatal(err)
		}
	}
	invalid := Tool{ID: uuid.NewString(), SourceHostname: "owner.github.io", SourceGitHubLogin: "Owner", Name: "Invalid", Category: "Dev", CanonicalURL: "https://evil.github.io/", Status: "active", CreatedAt: time.Now(), UpdatedAt: time.Now()}
	if err := db.Create(&invalid).Error; err != nil {
		t.Fatal(err)
	}
	items, err := r.List(ctx)
	if err != nil || len(items) != 3 {
		t.Fatalf("%+v %v", items, err)
	}
	if items[0].Name != "A" || items[1].Name != "A" || items[2].Name != "Z" || items[0].ID > items[1].ID {
		t.Fatalf("wrong ordering: %+v", items)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	if err := pool.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := r.List(ctx); err == nil {
		t.Fatal("closed database returned success")
	}
	if _, err := NewService(r).Create(ctx, principal, Input{Name: "Tool", Category: "Dev", URL: "https://owner.github.io/"}); err == nil {
		t.Fatal("closed database accepted write")
	}
}

func TestSQLRepositoryConcurrentDuplicates(t *testing.T) {
	db := integrationDB(t)
	principal := approvedContributor(t, db)
	r := NewRepository(db)
	const count = 8
	results := make(chan error, count)
	var wg sync.WaitGroup
	for i := 0; i < count; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := NewService(r).Create(context.Background(), principal, Input{Name: "Tool", Category: "Dev", URL: "https://OWNER.github.io:443/a/../tool/"})
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	success, duplicates := 0, 0
	for err := range results {
		if err == nil {
			success++
			continue
		}
		var duplicate *DuplicateError
		if errors.As(err, &duplicate) {
			duplicates++
		} else {
			t.Error(err)
		}
	}
	if success != 1 || duplicates != count-1 {
		t.Fatalf("success=%d duplicates=%d", success, duplicates)
	}
}

func TestSQLRepositoryRevocationWins(t *testing.T) {
	db := integrationDB(t)
	principal := approvedContributor(t, db)
	r := NewRepository(db)
	tx := db.Begin()
	if tx.Error != nil {
		t.Fatal(tx.Error)
	}
	defer tx.Rollback()
	if err := tx.Model(&contributors.Contributor{}).Where("id = ?", principal.ID).Update("status", "revoked").Error; err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	result := make(chan error, 1)
	go func() {
		_, err := NewService(r).Create(ctx, principal, Input{Name: "Tool", Category: "Dev", URL: "https://owner.github.io/tool/"})
		result <- err
	}()
	// Whether the request starts before or after commit, it cannot approve the
	// contributor whose revocation already holds the row lock.
	if err := tx.Commit().Error; err != nil {
		t.Fatal(err)
	}
	if err := <-result; !errors.Is(err, contributors.ErrNotApproved) {
		t.Fatalf("revocation lost: %v", err)
	}
}

func TestSQLRepositoryCreationHoldsContributorLock(t *testing.T) {
	db := integrationDB(t)
	principal := approvedContributor(t, db)
	locked, release := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	defer unblock()
	// Pause insertion after Create has acquired the contributor row lock.
	if err := db.Callback().Create().Before("gorm:create").Register("test_pause_tool_insert", func(tx *gorm.DB) {
		if tx.Statement.Table == "workbench_tools" {
			close(locked)
			<-release
		}
	}); err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 1)
	go func() {
		_, err := NewService(NewRepository(db)).Create(context.Background(), principal, Input{Name: "Tool", Category: "Dev", URL: "https://owner.github.io/tool/"})
		result <- err
	}()
	select {
	case <-locked:
	case <-time.After(5 * time.Second):
		t.Fatal("creation did not acquire contributor")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()
	if err := db.WithContext(ctx).Model(&contributors.Contributor{}).Where("id = ?", principal.ID).Update("status", "revoked").Error; err == nil {
		t.Fatal("revocation bypassed creation's contributor lock")
	}
	unblock()
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&contributors.Contributor{}).Where("id = ?", principal.ID).Update("status", "revoked").Error; err != nil {
		t.Fatal(err)
	}
	items, err := NewRepository(db).List(context.Background())
	if err != nil || len(items) != 1 {
		t.Fatalf("contributor revocation hid a published tool: %v %v", items, err)
	}
}

func TestContributorRevocationAndHistoricalTools(t *testing.T) {
	db := integrationDB(t)
	principal := approvedContributor(t, db)
	ctx := context.Background()
	service := NewService(NewRepository(db))
	// Pre-upgrade rows retain null attribution and remain publicly visible.
	legacy := Tool{ID: uuid.NewString(), SourceHostname: "owner.github.io", SourceGitHubLogin: "Owner", Name: "Legacy", Category: "Dev", CanonicalURL: "https://owner.github.io/legacy", Status: "active", CreatedAt: time.Now(), UpdatedAt: time.Now()}
	if err := db.Create(&legacy).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := service.Create(ctx, principal, Input{Name: "New", Category: "Dev", URL: "https://owner.github.io/new"}); err != nil {
		t.Fatal(err)
	}
	tx := db.Begin()
	if tx.Error != nil {
		t.Fatal(tx.Error)
	}
	defer tx.Rollback()
	if err := tx.Model(&contributors.Contributor{}).Where("id = ?", principal.ID).Update("status", "revoked").Error; err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 1)
	requestCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	go func() {
		_, err := service.Create(requestCtx, principal, Input{Name: "Blocked", Category: "Dev", URL: "https://owner.github.io/blocked"})
		result <- err
	}()
	if err := tx.Commit().Error; err != nil {
		t.Fatal(err)
	}
	if err := <-result; !errors.Is(err, contributors.ErrNotApproved) {
		t.Fatalf("revoked contributor accepted: %v", err)
	}
	items, err := service.List(ctx)
	if err != nil || len(items) != 2 {
		t.Fatalf("contributor revocation hid published tools: %v %v", items, err)
	}
}

func TestSQLRepositoryLockedUsernameAndOwnership(t *testing.T) {
	db := integrationDB(t)
	principal := approvedContributor(t, db)
	repository := NewRepository(db)
	ctx := context.Background()
	// Bypass service prechecks to prove the persistence boundary checks ownership too.
	in := Input{Name: "Other", Category: "Dev", URL: "https://other.github.io/tool/"}
	if _, err := repository.Create(ctx, principal, in, "other.github.io"); !errors.Is(err, ErrSourceNotWhitelisted) {
		t.Fatalf("cross-account URL accepted: %v", err)
	}
	if err := db.Model(&contributors.Contributor{}).Where("id = ?", principal.ID).Update("github_login", "Other").Error; err != nil {
		t.Fatal(err)
	}
	in.URL = "https://owner.github.io/tool/"
	if _, err := repository.Create(ctx, principal, in, "owner.github.io"); !errors.Is(err, contributors.ErrNotApproved) {
		t.Fatalf("stale session username accepted: %v", err)
	}
	principal.GitHubLogin = "Other"
	if _, err := repository.Create(ctx, principal, in, "owner.github.io"); !errors.Is(err, ErrSourceNotWhitelisted) {
		t.Fatalf("locked owner bypassed: %v", err)
	}
	in.URL = "https://other.github.io/tool/"
	if _, err := repository.Create(ctx, principal, in, "other.github.io"); err != nil {
		t.Fatal(err)
	}
	// An approved second account cannot inspect duplicate identity through creation.
	now := time.Now().UTC()
	second := contributors.Contributor{ID: uuid.NewString(), GitHubUserID: "43", GitHubLogin: "Owner", Status: "active", VerifiedAt: now, CreatedAt: now, UpdatedAt: now}
	if err := db.Create(&second).Error; err != nil {
		t.Fatal(err)
	}
	other := contributors.Principal{ID: second.ID, GitHubUserID: second.GitHubUserID, GitHubLogin: second.GitHubLogin}
	if _, err := repository.Create(ctx, other, in, "other.github.io"); !errors.Is(err, ErrSourceNotWhitelisted) {
		t.Fatalf("cross-account duplicate returned %v", err)
	}
	var count int64
	if err := db.Model(&Tool{}).Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("count=%d err=%v", count, err)
	}
}

func legacyIntegrationDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := integrationSchema(t, false)
	applyMigrationFixtures(t, db, "20261109_workbench_sources_and_tools.sql", "20261110_workbench_contributors.sql")
	return db
}

func applyMigrationFixtures(t *testing.T, db *gorm.DB, names ...string) {
	t.Helper()
	for _, name := range names {
		sql, err := os.ReadFile("../../../migrations/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if err := db.Exec(string(sql)).Error; err != nil {
			t.Fatal(err)
		}
	}
}

func TestLegacySourceUpgradePreservesCatalog(t *testing.T) {
	db := legacyIntegrationDB(t)
	stamp := time.Now().UTC().Truncate(time.Second)
	sourceID, hiddenID := uuid.NewString(), uuid.NewString()
	for _, source := range []struct{ id, login, host, status string }{
		{sourceID, "Original", "original.github.io", "active"},
		{hiddenID, "Hidden", "hidden.github.io", "revoked"},
	} {
		if err := db.Exec(`INSERT INTO workbench_github_sources (id, github_login, approved_hostname, status, verified_at, created_at, updated_at)
            VALUES (?, ?, ?, ?, ?, ?, ?)`, source.id, source.login, source.host, source.status, stamp, stamp, stamp).Error; err != nil {
			t.Fatal(err)
		}
	}
	principal := approvedContributor(t, db)
	visibleID, disabledID := uuid.NewString(), uuid.NewString()
	for _, tool := range []struct {
		id, source, url string
		contributor     *string
	}{
		{visibleID, sourceID, "https://original.github.io/tool/", &principal.ID},
		{disabledID, hiddenID, "https://hidden.github.io/tool/", nil},
	} {
		if err := db.Exec(`INSERT INTO workbench_tools (id, source_id, name, canonical_url, category, created_by_contributor_id, created_at, updated_at)
            VALUES (?, ?, 'Legacy', ?, 'Dev', ?, ?, ?)`, tool.id, tool.source, tool.url, tool.contributor, stamp, stamp).Error; err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 2; i++ {
		if err := migrations.Workbench(context.Background(), db); err != nil {
			t.Fatalf("upgrade run %d: %v", i, err)
		}
	}
	if db.Migrator().HasTable("workbench_github_sources") || db.Migrator().HasColumn("workbench_tools", "source_id") {
		t.Fatal("legacy whitelist remains")
	}
	var hostCount int64
	if err := db.Table("workbench_source_host_approvals").Count(&hostCount).Error; err != nil || hostCount != 0 {
		t.Fatalf("unexpected external hostname approvals after legacy upgrade: %d, %v", hostCount, err)
	}
	var rows []Tool
	if err := db.Order("canonical_url").Find(&rows).Error; err != nil || len(rows) != 2 {
		t.Fatalf("rows=%v err=%v", rows, err)
	}
	for _, row := range rows {
		if !row.CreatedAt.Equal(stamp) || !row.UpdatedAt.Equal(stamp) {
			t.Fatal("migration changed lifecycle timestamps")
		}
		if row.ID == disabledID && (row.Status != "disabled" || row.CreatedByContributorID != nil || row.SourceHostname != "hidden.github.io") {
			t.Fatalf("hidden legacy tool changed: %+v", row)
		}
		if row.ID == visibleID && (row.Status != "active" || row.CreatedByContributorID == nil || *row.CreatedByContributorID != principal.ID || row.SourceGitHubLogin != "Original") {
			t.Fatalf("legacy attribution changed: %+v", row)
		}
	}
	var count int64
	if err := db.Model(&contributors.Contributor{}).Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("unexpected approvals: %d %v", count, err)
	}
	items, err := NewRepository(db).List(context.Background())
	if err != nil || len(items) != 1 || items[0].ID != visibleID || items[0].GitHubLogin != "Original" {
		t.Fatalf("catalog=%v err=%v", items, err)
	}
}

func TestSourceHostApprovalsUpgradeFromOwnPages(t *testing.T) {
	db := legacyIntegrationDB(t)
	applyMigrationFixtures(t, db, "20261110_workbench_own_pages.sql")
	const approvalsTable = "workbench_source_host_approvals"
	if db.Migrator().HasTable(approvalsTable) {
		t.Fatal("own-Pages baseline already has hostname approvals")
	}

	ctx := context.Background()
	principal := approvedContributor(t, db)
	repository := NewRepository(db)
	input := Input{Name: "Existing tool", URL: "https://owner.github.io/tool/", Category: "Dev"}
	published, err := NewService(repository).Create(ctx, principal, input)
	if err != nil {
		t.Fatal(err)
	}

	for run := 1; run <= 2; run++ {
		if err := migrations.Workbench(ctx, db); err != nil {
			t.Fatalf("upgrade run %d: %v", run, err)
		}
		var count int64
		if err := db.Table(approvalsTable).Count(&count).Error; err != nil || count != 0 {
			t.Fatalf("upgrade run %d hostname approvals: %d, %v", run, count, err)
		}
		items, err := repository.List(ctx)
		if err != nil || len(items) != 1 || items[0].ID != published.ID ||
			items[0].URL != published.URL || items[0].GitHubLogin != principal.GitHubLogin {
			t.Fatalf("upgrade run %d catalog: %v, %v", run, items, err)
		}
	}
}

func TestWildcardSourceHostApprovalsUpgrade(t *testing.T) {
	db := legacyIntegrationDB(t)
	applyMigrationFixtures(t, db, "20261110_workbench_own_pages.sql", "20261208_workbench_source_host_approvals.sql")
	principal := approvedContributor(t, db)
	const hostname = "tools.example.com"
	const pattern = "*.example.com"
	grantSourceHost(t, db, principal.ID, hostname)

	ctx := context.Background()
	if err := migrations.Workbench(ctx, db); err != nil {
		t.Fatalf("upgrade exact-host approvals: %v", err)
	}
	grantSourceHost(t, db, principal.ID, pattern)
	if err := migrations.Workbench(ctx, db); err != nil {
		t.Fatalf("rerun wildcard migration: %v", err)
	}

	var hosts []string
	err := db.Table("workbench_source_host_approvals").
		Where("contributor_id = ? AND status = ?", principal.ID, "active").
		Order("hostname").Pluck("hostname", &hosts).Error
	if err != nil || len(hosts) != 2 || hosts[0] != pattern || hosts[1] != hostname {
		t.Fatalf("approvals after upgrade and rerun: %v, %v", hosts, err)
	}
}

func TestSourceHostApprovalsMigration(t *testing.T) {
	db := integrationDB(t)
	var count int64
	if err := db.Table("workbench_source_host_approvals").Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("fresh database hostname approvals: %d, %v", count, err)
	}
	principal := approvedContributor(t, db)
	otherID := uuid.NewString()
	if err := db.Exec(`INSERT INTO workbench_contributors
		(id, github_user_id, github_login, status, verified_at, created_at, updated_at)
		VALUES (?, '43', 'Other', 'active', now(), now(), now())`, otherID).Error; err != nil {
		t.Fatal(err)
	}
	insert := func(contributorID, hostname, status string) error {
		return db.Exec(`INSERT INTO workbench_source_host_approvals
			(contributor_id, hostname, status, verified_at, created_at, updated_at)
			VALUES (?, ?, ?, now(), now(), now())`, contributorID, hostname, status).Error
	}
	const hostname = "tools.example.com"
	if err := insert(principal.ID, hostname, "active"); err != nil {
		t.Fatal(err)
	}
	if err := insert(otherID, hostname, "revoked"); err != nil {
		t.Fatal(err)
	}
	if err := migrations.Workbench(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	for contributorID, want := range map[string]string{principal.ID: "active", otherID: "revoked"} {
		var status string
		err := db.Raw(`SELECT status FROM workbench_source_host_approvals WHERE contributor_id = ? AND hostname = ?`,
			contributorID, hostname).Row().Scan(&status)
		if err != nil || status != want {
			t.Fatalf("hostname approval after rerun: got %q, want %q, error %v", status, want, err)
		}
	}

	for _, test := range []struct {
		name, contributorID, hostname, status, sqlState string
	}{
		{name: "duplicate", contributorID: principal.ID, hostname: hostname, status: "active", sqlState: "23505"},
		{name: "unknown contributor", contributorID: uuid.NewString(), hostname: hostname, status: "active", sqlState: "23503"},
		{name: "unknown status", contributorID: principal.ID, hostname: "example.com", status: "pending", sqlState: "23514"},
		{name: "wildcard without dotted suffix", contributorID: principal.ID, hostname: "*.com", status: "active", sqlState: "23514"},
		{name: "multiple wildcards", contributorID: principal.ID, hostname: "*.*.example.com", status: "active", sqlState: "23514"},
		{name: "partial wildcard label", contributorID: principal.ID, hostname: "tools*.example.com", status: "active", sqlState: "23514"},
		{name: "interior wildcard", contributorID: principal.ID, hostname: "tools.*.example.com", status: "active", sqlState: "23514"},
		{name: "wildcard trailing dot", contributorID: principal.ID, hostname: "*.example.com.", status: "active", sqlState: "23514"},
		{name: "wildcard IP", contributorID: principal.ID, hostname: "*.127.0.0.1", status: "active", sqlState: "23514"},
		{name: "wildcard GitHub Pages", contributorID: principal.ID, hostname: "*.github.io", status: "active", sqlState: "23514"},
		{name: "wildcard GitHub Pages account", contributorID: principal.ID, hostname: "*.owner.github.io", status: "active", sqlState: "23514"},
		{name: "full URL", contributorID: principal.ID, hostname: "https://example.com", status: "active", sqlState: "23514"},
		{name: "port", contributorID: principal.ID, hostname: "example.com:443", status: "active", sqlState: "23514"},
		{name: "uppercase", contributorID: principal.ID, hostname: "Example.com", status: "active", sqlState: "23514"},
		{name: "trailing dot", contributorID: principal.ID, hostname: "example.com.", status: "active", sqlState: "23514"},
		{name: "empty label", contributorID: principal.ID, hostname: "example..com", status: "active", sqlState: "23514"},
		{name: "long label", contributorID: principal.ID, hostname: strings.Repeat("a", 64) + ".com", status: "active", sqlState: "23514"},
		{name: "IPv4", contributorID: principal.ID, hostname: "127.0.0.1", status: "active", sqlState: "23514"},
		{name: "IPv4 alias", contributorID: principal.ID, hostname: "127.0x1", status: "active", sqlState: "23514"},
		{name: "GitHub Pages", contributorID: principal.ID, hostname: "nested.other.github.io", status: "active", sqlState: "23514"},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := insert(test.contributorID, test.hostname, test.status)
			var databaseError interface{ SQLState() string }
			if !errors.As(err, &databaseError) || databaseError.SQLState() != test.sqlState {
				t.Fatalf("wanted SQLSTATE %s, got %v", test.sqlState, err)
			}
		})
	}
}
