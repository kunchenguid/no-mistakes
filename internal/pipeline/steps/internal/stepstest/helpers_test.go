package stepstest

import (
	"database/sql"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/db"
)

func schemaOf(t *testing.T, path string) []string {
	t.Helper()
	raw, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	rows, err := raw.Query("SELECT type || ' ' || name || ' ' || coalesce(sql, '') FROM sqlite_master ORDER BY 1")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// Read without db.Open, which would migrate an incomplete template again and
// hide the fault as lost time.
func TestMigratedDBTemplateNeedsNoMigration(t *testing.T) {
	template, err := migratedDB()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	templatePath := filepath.Join(dir, "template.db")
	if err := os.WriteFile(templatePath, template, 0o600); err != nil {
		t.Fatal(err)
	}
	freshPath := filepath.Join(dir, "fresh.db")
	fresh, err := db.Open(freshPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := fresh.Close(); err != nil {
		t.Fatal(err)
	}
	want := schemaOf(t, freshPath)
	if len(want) == 0 {
		t.Fatal("fresh database has no schema")
	}
	if got := schemaOf(t, templatePath); !slices.Equal(got, want) {
		t.Fatalf("template has %d schema entries, a fresh database has %d", len(got), len(want))
	}
}

func TestOpenTestDBCopiesArePrivate(t *testing.T) {
	first, second := OpenTestDB(t), OpenTestDB(t)
	repo, err := first.InsertRepo("/tmp/only-in-first", "https://example.com/r.git", "main")
	if err != nil {
		t.Fatal(err)
	}
	got, err := second.GetRepo(repo.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got != nil {
		t.Fatalf("second copy has the first copy's repo %s", got.ID)
	}
}
