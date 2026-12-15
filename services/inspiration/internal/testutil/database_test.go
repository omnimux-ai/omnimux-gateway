package testutil

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMigrationsDirResolvesSQLFiles(t *testing.T) {
	dir, err := migrationsDir()
	if err != nil {
		t.Fatalf("migrationsDir failed: %v", err)
	}
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("stat migrationsDir %q: %v", dir, err)
	}
	if !info.IsDir() {
		t.Fatalf("migrationsDir %q is not a directory", dir)
	}
	sqlFiles, err := filepath.Glob(filepath.Join(dir, "*.sql"))
	if err != nil {
		t.Fatalf("glob sql files in %q: %v", dir, err)
	}
	if len(sqlFiles) == 0 {
		t.Fatalf("expected at least one .sql migration file in %q", dir)
	}
}
