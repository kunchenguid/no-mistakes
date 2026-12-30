package db

import (
	"path/filepath"
	"testing"
)

func TestCopilotReviewRequestBudgetPersistsAcrossDatabaseReopen(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "test.db")
	first, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { first.Close() })
	if reserved, err := first.ReserveCopilotReviewRequest("pr", "head", 1, false); err != nil || !reserved {
		t.Fatalf("reservation=%v err=%v", reserved, err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	second, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { second.Close() })
	spent, status, _, err := second.CopilotReviewRequests("pr", "head")
	if err != nil || spent != 1 || status != CopilotRequestReserved {
		t.Fatalf("spend=%d status=%q err=%v", spent, status, err)
	}
	for _, tc := range []struct {
		pr, head string
		limit    int
		extra    bool
		want     bool
	}{
		{pr: "pr", head: "head", limit: 2},
		{pr: "pr", head: "head", limit: 1, extra: true},
		{pr: "pr", head: "new-head", limit: 1},
		{pr: "pr", head: "new-head", limit: 2, want: true},
		{pr: "other-pr", head: "head", limit: 1, want: true},
	} {
		reserved, err := second.ReserveCopilotReviewRequest(tc.pr, tc.head, tc.limit, tc.extra)
		if err != nil || reserved != tc.want {
			t.Fatalf("%+v: reservation=%v err=%v", tc, reserved, err)
		}
	}
}
