package intent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// writeRovoDevSession writes a session in the layout Rovo Dev CLI
// (~/.rovodev/sessions) and Rovo CLI (~/.rovo/sessions) both use: a small
// metadata.json and a session_context.json holding the pydantic-ai
// message_history. A nil meta skips metadata.json.
func writeRovoDevSession(t *testing.T, home, configDir, id string, meta map[string]any, history []map[string]any) string {
	t.Helper()
	sessionDir := filepath.Join(home, configDir, "sessions", id)
	if err := os.MkdirAll(sessionDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if meta != nil {
		writeJSONFile(t, filepath.Join(sessionDir, "metadata.json"), meta)
	}
	workspace, _ := meta["workspace_path"].(string)
	if workspace == "" {
		workspace = "/unused"
	}
	writeJSONFile(t, filepath.Join(sessionDir, "session_context.json"), map[string]any{
		"id":              id,
		"message_history": history,
		"timestamp":       1776477600,
		"initial_prompt":  "please add a foo function in internal/foo.go",
		"prompts":         []string{"please add a foo function in internal/foo.go"},
		"workspace_path":  workspace,
	})
	return sessionDir
}

func writeJSONFile(t *testing.T, path string, v any) {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func rovoDevMeta(workspace string) map[string]any {
	return map[string]any{
		"title":           "Add foo",
		"workspace_path":  workspace,
		"is_manual_title": false,
		"bookmarks":       []any{},
		"fork_data":       nil,
	}
}

func rovoDevHistory(answer string) []map[string]any {
	return []map[string]any{
		{"kind": "request", "timestamp": "2026-04-18T02:00:00.000001Z", "parts": []map[string]any{
			{"part_kind": "system-prompt", "content": "You are Rovo Dev."},
			{"part_kind": "user-prompt", "content": "please add a foo function in internal/foo.go"},
			{"part_kind": "user-prompt", "content": "<system-reminder>\nYou are in YOLO mode.\n</system-reminder>"},
		}},
		{"kind": "response", "timestamp": "2026-04-18T02:00:05.000001Z", "parts": []map[string]any{
			{"part_kind": "thinking", "content": "The user wants a foo function."},
			{"part_kind": "text", "content": "I'll add it."},
			{"part_kind": "tool-call", "tool_name": "create_file", "args": map[string]any{
				"file_path": "internal/foo.go", "initial_content": "package foo",
			}},
			{"part_kind": "tool-call", "tool_name": "open_files", "args": map[string]any{
				"file_paths": []string{"internal/foo_test.go", "go.mod"},
			}},
			{"part_kind": "tool-call", "tool_name": "find_and_replace_code", "args": `{"file_path": "internal/bar.go", "find": "a", "replace": "b"}`},
			{"part_kind": "tool-call", "tool_name": "open_files", "args": `{"file_paths": ["README.md"]}`},
		}},
		{"kind": "request", "timestamp": "2026-04-18T02:00:06.000001Z", "parts": []map[string]any{
			{"part_kind": "tool-return", "tool_name": "create_file", "content": "Successfully created internal/foo.go."},
			{"part_kind": "user-prompt", "content": "<system_reminder>Keep going.</system_reminder>"},
			{"part_kind": "user-prompt", "content": "You have used 2 iterations."},
		}},
		{"kind": "response", "timestamp": "2026-04-18T02:00:09.000001Z", "parts": []map[string]any{
			{"part_kind": "text", "content": answer},
		}},
	}
}

func discoverRovoDev(t *testing.T, home, origin string) []*Session {
	t.Helper()
	sessions, err := NewRovoDevReader().Discover(context.Background(), DiscoverOpts{
		HomeDir:     home,
		OriginCWD:   origin,
		WindowStart: time.Now().Add(-24 * time.Hour),
		WindowEnd:   time.Now().Add(24 * time.Hour),
	})
	if err != nil {
		t.Fatalf("discover: %v", err)
	}
	return sessions
}

func TestRovoDevReader_DiscoverAndLoad(t *testing.T) {
	repoCWD := t.TempDir()
	home := t.TempDir()
	writeRovoDevSession(t, home, ".rovo", "abc-123", rovoDevMeta(repoCWD), rovoDevHistory("Added Foo."))

	sessions := discoverRovoDev(t, home, repoCWD)
	if len(sessions) != 1 {
		t.Fatalf("got %d sessions, want 1", len(sessions))
	}
	s := sessions[0]
	if s.SessionID != "abc-123" || s.CWD != repoCWD {
		t.Errorf("session = %q in %q", s.SessionID, s.CWD)
	}

	if err := NewRovoDevReader().Load(context.Background(), s); err != nil {
		t.Fatalf("load: %v", err)
	}
	type turn struct {
		role Role
		text string
	}
	var got []turn
	for _, m := range s.Messages {
		got = append(got, turn{m.Role, m.Text})
	}
	want := []turn{
		{RoleUser, "please add a foo function in internal/foo.go"},
		{RoleAssistant, "I'll add it."},
		{RoleAssistant, "Added Foo."},
	}
	if len(got) != len(want) {
		t.Fatalf("messages = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("message %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	for _, path := range []string{"internal/foo.go", "internal/foo_test.go", "go.mod", "internal/bar.go", "README.md"} {
		if !slices.Contains(s.Messages[1].FilePaths, path) {
			t.Errorf("assistant FilePaths = %v, missing %q", s.Messages[1].FilePaths, path)
		}
	}
	wantTime := time.Date(2026, 4, 18, 2, 0, 0, 1000, time.UTC)
	if !s.Messages[0].Timestamp.Equal(wantTime) {
		t.Errorf("user timestamp = %v, want %v", s.Messages[0].Timestamp, wantTime)
	}
}

func TestRovoDevReader_ReadsRovoDevCLISessions(t *testing.T) {
	repoCWD := t.TempDir()
	home := t.TempDir()
	writeRovoDevSession(t, home, ".rovodev", "legacy-1", rovoDevMeta(repoCWD), rovoDevHistory("Added Foo."))

	sessions := discoverRovoDev(t, home, repoCWD)
	if len(sessions) != 1 || sessions[0].SessionID != "legacy-1" {
		t.Fatalf("sessions = %+v, want legacy-1", sessions)
	}
}

func TestRovoDevReader_PrefersNewerCopyOfMigratedSession(t *testing.T) {
	// Moving to Rovo CLI copies ~/.rovodev/sessions into ~/.rovo/sessions,
	// so the same session id can exist in both places. The ~/.rovo copy is
	// newer after the move; the ~/.rovodev one is when acli rovodev is still
	// used afterwards.
	for _, tc := range []struct{ newer, older string }{
		{newer: ".rovo", older: ".rovodev"},
		{newer: ".rovodev", older: ".rovo"},
	} {
		t.Run(tc.newer, func(t *testing.T) {
			repoCWD := t.TempDir()
			home := t.TempDir()
			oldDir := writeRovoDevSession(t, home, tc.older, "same-id", rovoDevMeta(repoCWD), rovoDevHistory("old answer"))
			writeRovoDevSession(t, home, tc.newer, "same-id", rovoDevMeta(repoCWD), rovoDevHistory("new answer"))
			old := time.Now().Add(-2 * time.Hour)
			if err := os.Chtimes(filepath.Join(oldDir, "session_context.json"), old, old); err != nil {
				t.Fatal(err)
			}

			sessions := discoverRovoDev(t, home, repoCWD)
			if len(sessions) != 1 {
				t.Fatalf("got %d sessions, want 1", len(sessions))
			}
			if err := NewRovoDevReader().Load(context.Background(), sessions[0]); err != nil {
				t.Fatalf("load: %v", err)
			}
			last := sessions[0].Messages[len(sessions[0].Messages)-1]
			if last.Text != "new answer" {
				t.Errorf("loaded %q, want the %s copy", last.Text, tc.newer)
			}
		})
	}
}

func TestRovoDevReader_WorkspaceFromSessionContext(t *testing.T) {
	repoCWD := t.TempDir()
	home := t.TempDir()
	sessionDir := writeRovoDevSession(t, home, ".rovo", "no-meta", rovoDevMeta(repoCWD), rovoDevHistory("Added Foo."))
	if err := os.Remove(filepath.Join(sessionDir, "metadata.json")); err != nil {
		t.Fatal(err)
	}

	sessions := discoverRovoDev(t, home, repoCWD)
	if len(sessions) != 1 || sessions[0].CWD != repoCWD {
		t.Fatalf("sessions = %+v, want one in %q", sessions, repoCWD)
	}
}

func TestRovoDevReader_FiltersByWorkspace(t *testing.T) {
	home := t.TempDir()
	writeRovoDevSession(t, home, ".rovo", "abc-123", rovoDevMeta(t.TempDir()), rovoDevHistory("Added Foo."))

	if sessions := discoverRovoDev(t, home, t.TempDir()); len(sessions) != 0 {
		t.Errorf("expected 0 sessions, got %d", len(sessions))
	}
}

func TestRovoDevReader_UnreadableSessionsFolder(t *testing.T) {
	repoCWD := t.TempDir()
	home := t.TempDir()
	writeRovoDevSession(t, home, ".rovo", "abc-123", rovoDevMeta(repoCWD), rovoDevHistory("Added Foo."))
	// A file where the folder should be makes ReadDir fail with an error
	// other than not-exist on Linux and macOS, also when running as root.
	// Windows doesn't report it, so only the first check runs there.
	breakSessionsFolder := func(configDir string) {
		t.Helper()
		path := filepath.Join(home, configDir, "sessions")
		if err := os.RemoveAll(path); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	breakSessionsFolder(".rovodev")
	if sessions := discoverRovoDev(t, home, repoCWD); len(sessions) != 1 {
		t.Fatalf("got %d sessions, want the one in ~/.rovo", len(sessions))
	}

	if runtime.GOOS == "windows" {
		return
	}
	breakSessionsFolder(".rovo")
	if _, err := NewRovoDevReader().Discover(context.Background(), DiscoverOpts{HomeDir: home, OriginCWD: repoCWD}); err == nil {
		t.Fatal("discover with no readable sessions folder: want an error")
	}
}

func TestRovoDevReader_NoSessionsDir(t *testing.T) {
	r := NewRovoDevReader()
	sessions, err := r.Discover(context.Background(), DiscoverOpts{HomeDir: t.TempDir()})
	if err != nil {
		t.Fatalf("discover: %v", err)
	}
	if len(sessions) != 0 {
		t.Errorf("expected 0 sessions, got %d", len(sessions))
	}
}

func TestIsRovoDevSyntheticUserText(t *testing.T) {
	for text, want := range map[string]bool{
		"<system-reminder>\nYou are in YOLO mode.\n</system-reminder>": true,
		"  <system_reminder>Keep going.</system_reminder>":             true,
		"<system_message>Context was compacted.</system_message>":      true,
		"You have used 3 iterations.":                                  true,
		"please add a foo function":                                    false,
		"what does <system-reminder> mean?":                            false,
		"You have used 3 iterations. Why so many?":                     false,
	} {
		if got := isRovoDevSyntheticUserText(text); got != want {
			t.Errorf("isRovoDevSyntheticUserText(%q) = %v, want %v", strings.TrimSpace(text), got, want)
		}
	}
}
