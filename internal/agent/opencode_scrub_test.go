package agent

import (
	"strings"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/types"
)

func TestOpenCodeLeaseRefusesScrubbingPasswords(t *testing.T) {
	for _, variable := range []string{"OPENCODE_PASSWORD", "OPENCODE_SERVER_PASSWORD"} {
		_, err := NewWithOptions(types.AgentOpenCode, "unused", nil, Options{EnvScrub: []string{variable}})
		if err == nil || !strings.Contains(err.Error(), variable) {
			t.Fatalf("expected lease credential refusal: %v", err)
		}
	}
}
