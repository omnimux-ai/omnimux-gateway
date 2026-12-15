// Package testutil provides isolated databases for integration tests.
package testutil

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	mysql "github.com/go-sql-driver/mysql"

	"omnimux-inspiration/internal/store"
)

func migrationsDir() (string, error) {
	if _, source, _, ok := runtime.Caller(0); ok && filepath.IsAbs(source) {
		candidate := filepath.Join(filepath.Dir(source), "..", "..", "migrations")
		if info, err := os.Stat(candidate); err == nil && info.IsDir() {
			return candidate, nil
		}
	}
	wd, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("locate migrations: getwd: %w", err)
	}
	dir := wd
	for {
		goMod := filepath.Join(dir, "go.mod")
		candidate := filepath.Join(dir, "migrations")
		if modInfo, modErr := os.Stat(goMod); modErr == nil && !modInfo.IsDir() {
			if migInfo, migErr := os.Stat(candidate); migErr == nil && migInfo.IsDir() {
				return candidate, nil
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return "", errors.New("locate migrations: neither source path nor module-root migrations directory exists")
}

// OpenDB returns a migrated, per-test database. SQLite is the default; setting
// INSPIRATION_TEST_MYSQL_DSN selects MySQL and requires CREATE/DROP DATABASE rights.
// The supplied database is never used: only a newly created database is dropped.
func OpenDB(t *testing.T) *store.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "test.db")
	if raw := os.Getenv("INSPIRATION_TEST_MYSQL_DSN"); raw != "" {
		cfg, err := mysql.ParseDSN(strings.TrimPrefix(raw, "mysql://"))
		if err != nil {
			t.Fatal("parse test MySQL DSN:", err)
		}
		cfg.DBName = ""
		cfg.ParseTime = true
		admin, err := sql.Open("mysql", cfg.FormatDSN())
		if err != nil {
			t.Fatal("open test MySQL admin:", err)
		}
		t.Cleanup(func() { _ = admin.Close() })
		var suffix [12]byte
		if _, err := rand.Read(suffix[:]); err != nil {
			t.Fatal("generate test database name:", err)
		}
		name := "inspiration_test_" + hex.EncodeToString(suffix[:])
		if _, err := admin.Exec("CREATE DATABASE `" + name + "` CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci"); err != nil {
			t.Fatal("create test MySQL database:", err)
		}
		t.Cleanup(func() {
			if _, err := admin.Exec("DROP DATABASE `" + name + "`"); err != nil {
				t.Error("drop owned test MySQL database:", err)
			}
		})
		cfg.DBName = name
		dsn = "mysql://" + cfg.FormatDSN()
	}
	db, err := store.Open(dsn)
	if err != nil {
		t.Fatal("open test database:", err)
	}
	sqlDB, err := db.DB.DB()
	if err != nil {
		t.Fatal("get test connection:", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	migDir, err := migrationsDir()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Migrate(migDir); err != nil {
		t.Fatal("migrate test database:", err)
	}
	return db
}
