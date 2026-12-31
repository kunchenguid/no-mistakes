package plugin

import (
	"context"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/scm"
)

// TestGetBoundPRState: GetPRState accepts a lookup by number alone, which
// cannot prove which PR it read; the bound read must refuse it.
func TestGetBoundPRState(t *testing.T) {
	host, transport := newTestHost(t, Options{})
	const reply = `{"pr":{"number":7,"url":"https://git.example.com/team/repo/pulls/7","base_branch":"main"},"state":"closed"}`
	transport.reply(reply)
	if state, err := host.GetBoundPRState(context.Background(), testPR()); err != nil || state != scm.PRStateClosed {
		t.Fatalf("GetBoundPRState() = %q, %v; want CLOSED", state, err)
	}
	if state, err := host.GetBoundPRState(context.Background(), &scm.PR{Number: "7"}); err == nil {
		t.Fatalf("GetBoundPRState() without a held URL = %q, want an error", state)
	}
	transport.reply(reply)
	if state, err := host.GetBoundPRState(context.Background(), &scm.PR{Number: "7", URL: "https://git.example.com/old/repo/pulls/7"}); err == nil {
		t.Fatalf("GetBoundPRState() for another repository's PR = %q, want an error", state)
	}
}
