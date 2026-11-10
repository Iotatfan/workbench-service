//go:build integration

package tools

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/iotatfan/workbench-service/internal/workbench/contributors"
	"github.com/iotatfan/workbench-service/internal/workbench/sources"
	"github.com/iotatfan/workbench-service/migrations"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Only explicitly supplied test infrastructure is used, never config.yml.
func approvedContributor(t *testing.T, db *gorm.DB) contributors.Principal {
	t.Helper()
	now := time.Now().UTC()
	row := contributors.Contributor{ID: uuid.NewString(), GitHubUserID: "42", GitHubLogin: "curator", Status: "active", VerifiedAt: now, CreatedAt: now, UpdatedAt: now}
	if err := db.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
	return contributors.Principal{ID: row.ID, GitHubUserID: row.GitHubUserID, GitHubLogin: row.GitHubLogin}
}

func integrationDB(t *testing.T) *gorm.DB {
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
	if err := migrations.Workbench(context.Background(), scoped); err != nil {
		t.Fatal(err)
	}
	if err := migrations.Workbench(context.Background(), scoped); err != nil {
		t.Fatalf("migration not rerunnable: %v", err)
	}
	return scoped
}

func approvedSource(t *testing.T, db *gorm.DB) sources.Source {
	t.Helper()
	now := time.Now().UTC()
	s := sources.Source{ID: uuid.NewString(), GitHubLogin: "Owner", ApprovedHostname: "owner.github.io", Status: "active", VerifiedAt: now, CreatedAt: now, UpdatedAt: now}
	if err := db.Create(&s).Error; err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSQLRepositoryCatalog(t *testing.T) {
	db := integrationDB(t)
	principal := approvedContributor(t, db)
	source := approvedSource(t, db)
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
	setStatus := func(status string) {
		t.Helper()
		if err := db.Model(&sources.Source{}).Where("id = ?", source.ID).Update("status", status).Error; err != nil {
			t.Fatal(err)
		}
	}
	setStatus("revoked")
	items, err = r.List(ctx)
	if err != nil || len(items) != 0 {
		t.Fatalf("revoked source visible: %v %v", items, err)
	}
	if _, err := NewService(r).Create(ctx, principal, in); !errors.Is(err, ErrSourceNotWhitelisted) {
		t.Fatalf("revoked duplicate returned %v", err)
	}
	setStatus("active")
	items, err = r.List(ctx)
	if err != nil || len(items) != 1 {
		t.Fatalf("restored source missing: %v %v", items, err)
	}
	if err := db.Model(&Tool{}).Where("id = ?", created.ID).Update("status", "disabled").Error; err != nil {
		t.Fatal(err)
	}
	items, err = r.List(ctx)
	if err != nil || len(items) != 0 {
		t.Fatalf("disabled tool visible: %v %v", items, err)
	}
	if err := db.Model(&sources.Source{}).Where("id = ?", source.ID).Update("approved_hostname", "other.github.io").Error; err == nil {
		t.Fatal("referenced hostname changed")
	}
	if _, err := NewService(r).Create(ctx, principal, Input{Name: "Unknown", Category: "Dev", URL: "https://unknown.github.io/"}); !errors.Is(err, ErrSourceNotWhitelisted) {
		t.Fatalf("unknown source returned %v", err)
	}
}

func TestSQLRepositoryOrderingAndStoredAuthority(t *testing.T) {
	db := integrationDB(t)
	principal := approvedContributor(t, db)
	s := approvedSource(t, db)
	r := NewRepository(db)
	ctx := context.Background()
	for _, in := range []Input{{Name: "Z", Category: "Dev", URL: "https://owner.github.io/z"}, {Name: "A", Category: "Dev", URL: "https://owner.github.io/b"}, {Name: "A", Category: "Dev", URL: "https://owner.github.io/a"}} {
		if _, err := NewService(r).Create(ctx, principal, in); err != nil {
			t.Fatal(err)
		}
	}
	invalid := Tool{ID: uuid.NewString(), SourceID: s.ID, Name: "Invalid", Category: "Dev", CanonicalURL: "https://evil.github.io/", Status: "active", CreatedAt: time.Now(), UpdatedAt: time.Now()}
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
	approvedSource(t, db)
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
	source := approvedSource(t, db)
	r := NewRepository(db)
	tx := db.Begin()
	if tx.Error != nil {
		t.Fatal(tx.Error)
	}
	defer tx.Rollback()
	if err := tx.Model(&sources.Source{}).Where("id = ?", source.ID).Update("status", "revoked").Error; err != nil {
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
	// source whose revocation already holds the row lock.
	if err := tx.Commit().Error; err != nil {
		t.Fatal(err)
	}
	if err := <-result; !errors.Is(err, ErrSourceNotWhitelisted) {
		t.Fatalf("revocation lost: %v", err)
	}
}

func TestSQLRepositoryCreationHoldsSourceLock(t *testing.T) {
	db := integrationDB(t)
	principal := approvedContributor(t, db)
	source := approvedSource(t, db)
	locked, release := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	defer unblock()
	// Pause insertion after Create has acquired the source row lock.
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
		t.Fatal("creation did not acquire source")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()
	if err := db.WithContext(ctx).Model(&sources.Source{}).Where("id = ?", source.ID).Update("status", "revoked").Error; err == nil {
		t.Fatal("revocation bypassed creation's source lock")
	}
	unblock()
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&sources.Source{}).Where("id = ?", source.ID).Update("status", "revoked").Error; err != nil {
		t.Fatal(err)
	}
	items, err := NewRepository(db).List(context.Background())
	if err != nil || len(items) != 0 {
		t.Fatalf("subsequent revocation did not hide tool: %v %v", items, err)
	}
}

func TestContributorRevocationAndHistoricalTools(t *testing.T) {
	db := integrationDB(t)
	principal := approvedContributor(t, db)
	source := approvedSource(t, db)
	ctx := context.Background()
	service := NewService(NewRepository(db))
	// Pre-upgrade rows retain null attribution and remain publicly visible.
	legacy := Tool{ID: uuid.NewString(), SourceID: source.ID, Name: "Legacy", Category: "Dev", CanonicalURL: "https://owner.github.io/legacy", Status: "active", CreatedAt: time.Now(), UpdatedAt: time.Now()}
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
