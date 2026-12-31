package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/config"
	"github.com/kunchenguid/no-mistakes/internal/runenv"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

// The rule these tests check comes from issue #1820: with test.agent_env set,
// the Test agent runs with exactly the values the operator named, and Push, PR,
// CI and CI repair keep their own login.

const fakeAgentDirEnv = "NM_TEST_FAKE_AGENT_DIR"

// fakeAgentProcess installs an executable that re-enters this test binary as
// TestFakeAgentProcess, and returns it with the folder its processes report to
// once fakeAgentDirEnv names it for them.
func fakeAgentProcess(t *testing.T) (bin, dir string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	dir = filepath.Join(root, "reports")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	bin = filepath.Join(root, "fake-agent")
	script := "#!/bin/sh\nexec '" + self + "' '-test.run=^TestFakeAgentProcess$' -- \"$@\"\n"
	if runtime.GOOS == "windows" {
		bin += ".cmd"
		script = "@\"" + self + "\" \"-test.run=^TestFakeAgentProcess$\" -- %*\r\n"
	}
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin, dir
}

type fakeAgentTurn struct {
	Token string
	Addr  string
	PID   int
}

// running asks the address for its process, because another test may already
// hold the port a stopped server gave back.
func (turn fakeAgentTurn) running() bool {
	resp, err := http.Get("http://" + turn.Addr)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return string(body) == strconv.Itoa(turn.PID)
}

// TestFakeAgentProcess is the body of that executable. It reports the
// environment it was started with. As `serve` it stays up like OpenCode and
// Rovo Dev do, reports each session request, and refuses it, which ends the
// turn.
func TestFakeAgentProcess(t *testing.T) {
	dir := os.Getenv(fakeAgentDirEnv)
	separator := slices.Index(os.Args, "--")
	if dir == "" || separator < 0 {
		return
	}
	args := os.Args[separator+1:]
	report := func(kind string, value any) {
		data, err := json.Marshal(value)
		if err == nil {
			err = os.WriteFile(filepath.Join(dir, fmt.Sprintf("%s-%d-%d.json", kind, time.Now().UnixNano(), os.Getpid())), data, 0o644)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(3)
		}
	}
	if slices.Contains(args, "--version") {
		fmt.Println(os.Getenv("NM_TEST_FAKE_AGENT_VERSION"))
		os.Exit(0)
	}
	report("env", os.Environ())
	if !slices.Contains(args, "serve") || os.Getenv("NM_TEST_FAKE_AGENT_SERVE") == "" {
		os.Exit(1)
	}
	addr := "127.0.0.1:" + args[len(args)-1]
	if i := slices.Index(args, "--port"); i >= 0 {
		addr = "127.0.0.1:" + args[i+1]
	}
	// An adapter that loses its server must fail the test, not leave this behind.
	time.AfterFunc(time.Minute, func() { os.Exit(1) })
	err := http.ListenAndServe(addr, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			report("turn", fakeAgentTurn{Token: os.Getenv("GH_TOKEN"), Addr: addr, PID: os.Getpid()})
			http.Error(w, "the fake agent has no sessions", http.StatusNotFound)
			return
		}
		fmt.Fprint(w, os.Getpid())
	}))
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}

// fakeAgentReports returns the reports of one kind in the order they were made
// and removes them.
func fakeAgentReports[T any](t *testing.T, dir, kind string) []T {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(dir, kind+"-*.json"))
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(paths)
	var out []T
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var report T
		if err := json.Unmarshal(data, &report); err != nil {
			t.Fatalf("%s: %v\n%s", path, err, data)
		}
		out = append(out, report)
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	return out
}

// Every adapter starts its agent with exactly the configured values, whatever
// the daemon's own environment holds and whatever a forge profile sets or
// removes, and a variable the operator did not name stays as it was. One
// variable stands for each combination, so one process per adapter covers all.
//
// The second half guards the loader's list of refused names: a variable an
// adapter sets or strips itself could not carry a configured value, so
// test.agent_env must refuse it at load instead of accepting it without effect.
func TestEveryAdapterDeliversExactlyTheTurnEnvironment(t *testing.T) {
	const unset = "<unset>"
	want := map[string]string{}
	overlay := runenv.Overlay{Set: map[string]string{}}
	var turnEnv []string
	for _, ambient := range []string{"absent", "present"} {
		for _, profile := range []string{"silent", "sets", "removes"} {
			for _, configured := range []string{"unnamed", "value", "empty"} {
				name := strings.ToUpper("NM_CASE_" + ambient + "_" + profile + "_" + configured)
				want[name] = unset
				if ambient == "present" {
					t.Setenv(name, "from-the-daemon")
					want[name] = "from-the-daemon"
				}
				switch profile {
				case "sets":
					overlay.Set[name] = "from-the-forge-profile"
					want[name] = "from-the-forge-profile"
				case "removes":
					overlay.Unset = append(overlay.Unset, name)
					want[name] = unset
				}
				switch configured {
				case "value":
					turnEnv = append(turnEnv, name+"=from-test-agent-env")
					want[name] = "from-test-agent-env"
				case "empty":
					turnEnv = append(turnEnv, name+"=")
					want[name] = ""
				}
			}
		}
	}
	// Git identity and injected Git settings are what the shared agent
	// environment strips, so they must be present to be seen missing.
	for _, name := range []string{
		"GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL", "GIT_AUTHOR_DATE",
		"GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL", "GIT_COMMITTER_DATE",
		"GIT_CONFIG_PARAMETERS", "GIT_CONFIG_KEY_0", "GIT_CONFIG_VALUE_0",
	} {
		t.Setenv(name, "")
	}
	t.Setenv("GIT_CONFIG_COUNT", "0")
	bin, dir := fakeAgentProcess(t)
	overlay.Set[fakeAgentDirEnv] = dir
	// The shell that starts the fake agent changes the first four itself.
	outsideTheRule := func(name string) bool {
		return slices.Contains([]string{"_", "SHLVL", "OLDPWD", "PROMPT"}, name) || strings.HasPrefix(name, "NM_CASE_") || strings.HasPrefix(name, "NM_TEST_")
	}

	for _, tc := range []struct {
		name    types.AgentName
		version string
	}{
		{name: types.AgentClaude},
		{name: types.AgentCodex},
		{name: types.AgentGrok},
		{name: types.AgentRovoDev},
		{name: types.AgentOpenCode, version: "1.0.0"},
		{name: types.AgentOpenCode, version: "2.0.0"},
		{name: types.AgentPi},
		{name: types.AgentCopilot},
		{name: types.AgentCursor},
		{name: types.AgentDevin},
		{name: types.AgentAntigravity},
		{name: "acp:some-target"},
	} {
		t.Run(string(tc.name)+tc.version, func(t *testing.T) {
			t.Setenv("NM_TEST_FAKE_AGENT_VERSION", tc.version)
			ambient := resolveAgentEnv(os.Environ())
			ag, err := NewWithOptions(tc.name, bin, nil, Options{Environment: overlay})
			if err != nil {
				t.Fatal(err)
			}
			defer ag.Close()
			if _, err := ag.Run(t.Context(), RunOpts{Prompt: "drive the scenario", CWD: t.TempDir(), Env: turnEnv, PrivateEnv: true}); err == nil {
				t.Fatal("the fake agent exits without a result, so the turn must fail")
			}
			started := fakeAgentReports[[]string](t, dir, "env")
			if len(started) == 0 {
				t.Fatal("the adapter started no agent process")
			}
			for _, env := range started {
				got := resolveAgentEnv(env)
				for name, value := range want {
					actual, ok := got[name]
					if !ok {
						actual = unset
					}
					if actual != value {
						t.Errorf("%s = %q, want %q", name, actual, value)
					}
				}

				for name := range ambient {
					if _, kept := got[name]; !kept && !outsideTheRule(name) {
						requireRefusedByTestAgentEnv(t, name, "strips")
					}
				}
				for name, value := range got {
					if before, had := ambient[name]; (!had || before != value) && !outsideTheRule(name) {
						requireRefusedByTestAgentEnv(t, name, "sets")
					}
				}
			}
		})
	}
}

// test.agent_env is opt-in: without it, an Antigravity turn keeps the
// environment it had before the setting existed.
func TestAntigravityPassesTheTurnEnvironmentOnOnlyWhenPrivate(t *testing.T) {
	bin, dir := fakeAgentProcess(t)
	for _, tc := range []struct {
		private bool
		want    string
	}{
		{private: false, want: "from-the-daemon"},
		{private: true, want: "from-the-turn"},
	} {
		ag, err := NewWithOptions(types.AgentAntigravity, bin, nil, Options{Environment: runenv.Overlay{Set: map[string]string{
			fakeAgentDirEnv: dir, "NM_CASE_TURN": "from-the-daemon",
		}}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ag.Run(t.Context(), RunOpts{Prompt: "work", CWD: t.TempDir(), Env: []string{"NM_CASE_TURN=from-the-turn"}, PrivateEnv: tc.private}); err == nil {
			t.Fatal("the fake agent exits without a result, so the turn must fail")
		}
		started := fakeAgentReports[[]string](t, dir, "env")
		if len(started) == 0 {
			t.Fatal("the adapter started no agent process")
		}
		for _, env := range started {
			if got := resolveAgentEnv(env)["NM_CASE_TURN"]; got != tc.want {
				t.Errorf("private %v: NM_CASE_TURN = %q, want %q", tc.private, got, tc.want)
			}
		}
	}
}

func requireRefusedByTestAgentEnv(t *testing.T, name, does string) {
	t.Helper()
	if _, err := config.LoadGlobalFromBytes([]byte("test:\n  agent_env:\n    " + name + ": x\n")); err == nil {
		t.Errorf("the adapter %s %s itself, but test.agent_env accepts it", does, name)
	}
}

// OpenCode and Rovo Dev keep one server for a whole run. In every order of
// three turns, a Test turn with configured values must neither miss them on the
// server Review started nor leave its own server to Document or CI repair, and
// the other steps must keep sharing their one server.
func TestManagedServersKeepPrivateTurnsApart(t *testing.T) {
	t.Parallel()
	const (
		login       = "the-operators-own-login"
		placeholder = "placeholder-not-a-token"
	)
	for _, name := range []types.AgentName{types.AgentOpenCode, types.AgentRovoDev} {
		for order := range 8 {
			turns := []bool{order&4 != 0, order&2 != 0, order&1 != 0}
			label := string(name)
			for _, private := range turns {
				if private {
					label += "/test"
				} else {
					label += "/other"
				}
			}
			t.Run(label, func(t *testing.T) {
				t.Parallel()
				bin, dir := fakeAgentProcess(t)
				ag, err := NewWithOptions(name, bin, nil, Options{Environment: runenv.Overlay{Set: map[string]string{
					"GH_TOKEN":                   login,
					"NM_TEST_FAKE_AGENT_VERSION": "1.0.0",
					"NM_TEST_FAKE_AGENT_SERVE":   "1",
					fakeAgentDirEnv:              dir,
				}}})
				if err != nil {
					t.Fatal(err)
				}
				defer ag.Close()
				var shared fakeAgentTurn
				for i, private := range turns {
					opts := RunOpts{Prompt: "work", CWD: t.TempDir()}
					want := login
					if private {
						opts.Env, opts.PrivateEnv = []string{"GH_TOKEN=" + placeholder}, true
						want = placeholder
					}
					if _, err := ag.Run(context.Background(), opts); err == nil {
						t.Fatal("the fake server has no sessions, so the turn must fail")
					}
					served := fakeAgentReports[fakeAgentTurn](t, dir, "turn")
					if len(served) != 1 {
						t.Fatalf("turn %d reached %d servers, want 1", i, len(served))
					}
					if served[0].Token != want {
						t.Errorf("turn %d ran with GH_TOKEN=%q, want %q", i, served[0].Token, want)
					}
					if private {
						deadline := time.Now().Add(10 * time.Second)
						for served[0].running() && time.Now().Before(deadline) {
							time.Sleep(50 * time.Millisecond)
						}
						if served[0].running() {
							t.Errorf("turn %d left its private server running", i)
						}
						continue
					}
					if shared.PID != 0 && served[0].PID != shared.PID {
						t.Errorf("turn %d used server process %d, want the shared one, %d", i, served[0].PID, shared.PID)
					}
					shared = served[0]
				}
			})
		}
	}
}
