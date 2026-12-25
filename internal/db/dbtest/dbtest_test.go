package dbtest

import (
	"path/filepath"
	"testing"
)

func TestOpenGivesEachPathItsOwnDatabaseAndKeepsAnExistingOne(t *testing.T) {
	dir := t.TempDir()
	first, err := Open(filepath.Join(dir, "first.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := first.InsertRepoWithID("repo", "/work", "https://example.com/repo", "main"); err != nil {
		t.Fatal(err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}

	for name, want := range map[string]bool{"first.db": true, "second.db": false} {
		database, err := Open(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		repo, err := database.GetRepo("repo")
		if err != nil {
			t.Fatal(err)
		}
		if got := repo != nil; got != want {
			t.Errorf("%s has the repository: %v, want %v", name, got, want)
		}
		if err := database.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
