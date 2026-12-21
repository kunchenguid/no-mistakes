package agent

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/types"
)

func TestOpenCodeLeaseRefusesScrubbingBothPasswords(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX version fixture")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "opencode")
	marker := filepath.Join(dir, "started")
	script := "#!/bin/sh\nif [ \"$1\" = --version ]; then printf '2.0.32\\n'; exit 0; fi\ntouch \"$START_MARKER\"\nexit 1\n"
	if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("START_MARKER", marker)
	created, err := NewWithOptions(types.AgentOpenCode, bin, nil, Options{EnvScrub: []string{"OPENCODE_PASSWORD", "OPENCODE_SERVER_PASSWORD"}})
	if err != nil {
		t.Fatal(err)
	}
	defer created.Close()
	_, err = created.(*opencodeAgent).ensureServer(context.Background(), dir, nil)
	if err == nil || !strings.Contains(err.Error(), "lease password") {
		t.Fatalf("expected incompatible lease policy: %v", err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("server launched: %v", err)
	}
}
