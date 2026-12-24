package intent

import (
	"context"
	"os"
	"testing"
)

func TestRovoDevReader_RealLocalSessions(t *testing.T) {
	if os.Getenv("NM_TEST_REAL_ROVODEV") != "1" {
		t.Skip("set NM_TEST_REAL_ROVODEV=1 to validate against local ~/.rovo/sessions and ~/.rovodev/sessions")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatalf("home: %v", err)
	}
	sessions, err := NewRovoDevReader().Discover(context.Background(), DiscoverOpts{HomeDir: home})
	if err != nil {
		t.Fatalf("discover real Rovo Dev sessions: %v", err)
	}
	if len(sessions) == 0 {
		t.Fatal("no real Rovo Dev sessions discovered")
	}
	loaded := 0
	messages := 0
	for _, s := range sessions {
		if err := NewRovoDevReader().Load(context.Background(), s); err != nil {
			t.Fatalf("load real Rovo Dev session %q: %v", s.SessionID, err)
		}
		if len(s.Messages) > 0 {
			loaded++
			messages += len(s.Messages)
		}
	}
	if loaded == 0 {
		t.Fatal("real Rovo Dev sessions loaded but produced no user/assistant messages")
	}
	t.Logf("loaded %d/%d real Rovo Dev sessions with %d extracted user/assistant messages", loaded, len(sessions), messages)
}
