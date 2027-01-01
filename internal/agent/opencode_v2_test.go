package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/agentcfg"
)

// These fixtures implement the published V2 OpenAPI and session-event contract,
// not the V1 adapter's wire types. The full pipeline fixture and opt-in real
// OpenCode smoke test cover process startup independently of this HTTP boundary.
type opencodeV2Fixture struct {
	mu            sync.Mutex
	calls         []string
	created       map[string]json.RawMessage
	prompt        string
	outcome       string
	pages         []string
	recoveryPages []string
	denyStatus    int
	events        string
	defaultModel  bool
	wait          func(http.ResponseWriter, *http.Request)
}

func (f *opencodeV2Fixture) server(t *testing.T) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.calls = append(f.calls, r.Method+" "+r.URL.Path)
		f.mu.Unlock()
		switch r.Method + " " + r.URL.Path {
		case "GET /api/model/default":
			if r.URL.Query().Get("location[directory]") == "" {
				t.Error("default model lookup lost its worktree location")
			}
			if f.defaultModel {
				fmt.Fprint(w, `{"data":{"providerID":"provider-fixture","id":"default-fixture"}}`)
			} else {
				fmt.Fprint(w, `{"data":null}`)
			}
		case "POST /api/session":
			if err := json.NewDecoder(r.Body).Decode(&f.created); err != nil {
				t.Error(err)
			}
			fmt.Fprint(w, `{"data":{"id":"ses_fixture"}}`)
		case "GET /api/event":
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, f.events)
			// Ending the volatile stream is deliberate. Only the wait/projection
			// boundary may establish the final answer or absence of tool effects.
		case "PATCH /api/session/ses_fixture":
			var body struct {
				Permissions []map[string]string `json:"permissions"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Permissions) != 1 ||
				body.Permissions[0]["action"] != "*" || body.Permissions[0]["resource"] != "*" || body.Permissions[0]["effect"] != "deny" {
				t.Errorf("expected blanket tool denial, got %+v (%v)", body, err)
			}
			if f.denyStatus != 0 {
				w.WriteHeader(f.denyStatus)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		case "POST /api/session/ses_fixture/prompt":
			var body map[string]json.RawMessage
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			if len(body) != 1 {
				t.Errorf("V2 prompt must not carry ignored V1 format/model fields: %v", body)
			}
			if err := json.Unmarshal(body["text"], &f.prompt); err != nil {
				t.Error(err)
			}
			if f.count("POST /api/session/ses_fixture/prompt") == 2 && f.count("POST /api/session") == 1 {
				if f.count("PATCH /api/session/ses_fixture") != 1 || !strings.Contains(f.prompt, "Do not use tools") || strings.Contains(f.prompt, "original task") {
					t.Errorf("unsafe recovery prompt: %q", f.prompt)
				}
				fmt.Fprint(w, `{"data":{"id":"msg_recover","type":"user"}}`)
				return
			}
			fmt.Fprint(w, `{"data":{"id":"msg_prompt","type":"user"}}`)
		case "POST /api/experimental/session/ses_fixture/wait":
			if f.wait != nil {
				f.wait(w, r)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		case "GET /api/session/ses_fixture":
			outcome := f.outcome
			if outcome == "" {
				outcome = "succeeded"
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]string{"id": "ses_fixture", "outcome": outcome}})
		case "GET /api/session/ses_fixture/message":
			index := 0
			if r.URL.Query().Get("cursor") != "" {
				if r.URL.Query().Get("order") != "" {
					t.Error("cursor requests must not repeat order")
				}
				if r.URL.Query().Get("cursor") != "page-2" {
					t.Error("unexpected cursor")
				}
				index = 1
			} else if r.URL.Query().Get("order") != "asc" {
				t.Error("messages must be read chronologically")
			}
			pages := f.pages
			if f.count("PATCH /api/session/ses_fixture") != 0 {
				pages = f.recoveryPages
			}
			if index >= len(pages) {
				t.Error("unexpected projection page")
				http.Error(w, "bad page", 500)
				return
			}
			fmt.Fprint(w, pages[index])
		case "POST /api/session/ses_fixture/interrupt":
			fmt.Fprint(w, `{"interrupted":false}`)
		case "DELETE /api/session/ses_fixture":
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected protocol request: %s %s", r.Method, r.URL.Path)
			http.Error(w, "V1 API unavailable", http.StatusMethodNotAllowed)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func (f *opencodeV2Fixture) count(methodPath string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, call := range f.calls {
		if call == methodPath {
			n++
		}
	}
	return n
}

func v2Page(text string) string {
	encoded, _ := json.Marshal(text)
	return `{"data":[{"id":"msg_final","type":"assistant","content":[{"type":"reasoning","text":"not output"},{"type":"text","text":` + string(encoded) + `}],"tokens":{"input":12,"output":5,"cache":{"read":3,"write":2}}}],"cursor":{"next":null}}`
}

func v2Agent(server *httptest.Server) *opencodeAgent {
	return &opencodeAgent{bin: "opencode", server: &managedServer{port: mustParsePort(server.URL)}, v2: true}
}

func TestOpencodeV2_FullLifecycleUsesAsyncCompletionAndValidatesFinalJSON(t *testing.T) {
	f := &opencodeV2Fixture{pages: []string{v2Page(`{"summary":"final only"}`)}, events: `data: {"type":"session.text.delta","data":{"sessionID":"ses_other","delta":"FOREIGN"}}

data: {"type":"session.text.delta","data":{"sessionID":"ses_fixture","assistantMessageID":"msg_final","ordinal":0,"delta":"progress"}}

`}
	a := v2Agent(f.server(t))
	a.profile = agentcfg.Profile{Model: "provider-fixture/model-fixture", Effort: "high"}
	var chunks strings.Builder
	result, err := a.Run(context.Background(), RunOpts{CWD: t.TempDir(), Prompt: "review the actual change", JSONSchema: json.RawMessage(`{"type":"object","properties":{"summary":{"type":"string"}},"required":["summary"]}`), OnChunk: func(s string) { chunks.WriteString(s) }})
	if err != nil {
		t.Fatal(err)
	}
	if string(result.Output) != `{"summary":"final only"}` {
		t.Fatalf("wrong authoritative output: %s", result.Output)
	}
	// The streamed delta "progress" is buffered and replaced by the complete
	// fetched text at final reconciliation, so displayed progress is complete
	// rather than a stale fragment.
	if chunks.String() != `{"summary":"final only"}` {
		t.Fatalf("wrong streamed text: %q", chunks.String())
	}
	if result.Usage.InputTokens != 17 || result.Usage.OutputTokens != 5 || result.Usage.CacheReadTokens != 3 || result.Usage.CacheCreationTokens != 2 {
		t.Fatalf("wrong usage: %+v", result.Usage)
	}
	var model opencodeV2Model
	if err := json.Unmarshal(f.created["model"], &model); err != nil {
		t.Fatal(err)
	}
	if model.ID != "model-fixture" || model.ProviderID != "provider-fixture" || model.Variant != "high" {
		t.Fatalf("model selection lost: %+v", model)
	}
	if !strings.Contains(f.prompt, "review the actual change") || !strings.Contains(f.prompt, `"required":["summary"]`) {
		t.Fatalf("emitted schema instruction missing: %s", f.prompt)
	}
	for _, call := range []string{"POST /api/session", "POST /api/session/ses_fixture/prompt", "POST /api/experimental/session/ses_fixture/wait", "POST /api/session/ses_fixture/interrupt", "DELETE /api/session/ses_fixture"} {
		if f.count(call) != 1 {
			t.Errorf("%s calls = %d", call, f.count(call))
		}
	}
}

func TestOpencodeV2_EffortOnlyUsesTheLocationsDefaultModel(t *testing.T) {
	f := &opencodeV2Fixture{defaultModel: true, pages: []string{v2Page("OK")}}
	a := v2Agent(f.server(t))
	a.profile = agentcfg.Profile{Effort: "high"}
	_, err := a.Run(context.Background(), RunOpts{CWD: t.TempDir(), Prompt: "answer"})
	if err != nil {
		t.Fatal(err)
	}
	var model opencodeV2Model
	if err := json.Unmarshal(f.created["model"], &model); err != nil {
		t.Fatal(err)
	}
	if model.ID != "default-fixture" || model.Variant != "high" {
		t.Fatalf("effort default model lost: %+v", model)
	}
}

func TestOpencodeV2_ProviderFailureCannotBecomeAnAnswerOrAReplayedTurn(t *testing.T) {
	f := &opencodeV2Fixture{outcome: "failed", pages: []string{`{"data":[{"id":"msg_failed","type":"assistant","content":[{"type":"text","text":"{\"summary\":\"looks valid\"}"}],"error":{"type":"provider","message":"503 temporary rate limit","status":503}}],"cursor":{}}`}}
	_, err := v2Agent(f.server(t)).Run(context.Background(), RunOpts{CWD: t.TempDir(), Prompt: "do work", JSONSchema: json.RawMessage(`{"type":"object"}`)})
	if err == nil || !strings.Contains(err.Error(), "503 temporary rate limit") {
		t.Fatalf("provider error lost: %v", err)
	}
	if f.count("POST /api/session/ses_fixture/prompt") != 1 {
		t.Fatal("admitted failure replayed")
	}
}

func TestOpencodeV2_PaginationFindsEarlierToolEffectsBeforeRejectingFinalOutput(t *testing.T) {
	f := &opencodeV2Fixture{pages: []string{
		`{"data":[{"id":"msg_tool","type":"assistant","content":[{"type":"tool","id":"tool_effect","name":"shell","state":{"status":"completed"}}],"tokens":{"input":10,"output":2}}],"cursor":{"next":"page-2"}}`,
		// Malformed JSON, not a prose ending eligible for same-session recovery.
		v2Page(`{"summary":"503 temporarily unavailable"`),
	}}
	result, err := v2Agent(f.server(t)).Run(context.Background(), RunOpts{CWD: t.TempDir(), Prompt: "do work", JSONSchema: json.RawMessage(`{"type":"object"}`)})
	if err == nil || !IsStructuredOutputRejected(err) || !opencodeReplayUnsafe(err) {
		t.Fatalf("schema failure lost tool-evidence fence: %v", err)
	}
	if result == nil || result.Usage.InputTokens != 27 {
		t.Fatalf("earlier usage lost: %+v", result)
	}
	if f.count("GET /api/session/ses_fixture/message") != 2 || f.count("POST /api/session/ses_fixture/prompt") != 1 {
		t.Fatal("projection incomplete or turn replayed")
	}
}

func TestOpencodeV2_CancellationInterruptsAndDeletesOnlyItsOwnedSession(t *testing.T) {
	entered := make(chan struct{})
	f := &opencodeV2Fixture{wait: func(w http.ResponseWriter, r *http.Request) { close(entered); <-r.Context().Done() }}
	a := v2Agent(f.server(t))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := a.Run(ctx, RunOpts{CWD: t.TempDir(), Prompt: "work"}); done <- err }()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("did not reach running wait")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancellation lost: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("cancellation hung")
	}
	if f.count("POST /api/session/ses_fixture/interrupt") != 1 || f.count("DELETE /api/session/ses_fixture") != 1 {
		t.Fatal("owned execution was not cleaned up")
	}
}

func TestOpencodeV2_ProjectionWithoutContentCannotProveNoTools(t *testing.T) {
	f := &opencodeV2Fixture{pages: []string{`{"data":[{"id":"msg_bad","type":"assistant"}],"cursor":{}}`}}
	_, err := v2Agent(f.server(t)).Run(context.Background(), RunOpts{CWD: t.TempDir(), Prompt: "work"})
	if err == nil || !opencodeReplayUnsafe(err) {
		t.Fatalf("incomplete evidence did not fail closed: %v", err)
	}
}

func TestOpencodeV2_BackfillsOnlyTheMissingFinalStreamSuffix(t *testing.T) {
	f := &opencodeV2Fixture{pages: []string{v2Page("prefix and final suffix")}, events: `data: {"type":"session.text.delta","data":{"sessionID":"ses_fixture","assistantMessageID":"msg_final","ordinal":0,"delta":"prefix"}}

`}
	var chunks strings.Builder
	result, err := v2Agent(f.server(t)).Run(context.Background(), RunOpts{CWD: t.TempDir(), Prompt: "work", OnChunk: func(text string) { chunks.WriteString(text) }})
	if err != nil {
		t.Fatal(err)
	}
	if result.Text != "prefix and final suffix" || chunks.String() != result.Text {
		t.Fatalf("stream/projection reconciliation duplicated or lost output: %q / %q", chunks.String(), result.Text)
	}
}

func TestOpencodeV2_RecoversDisplayedProgressWhenTheFirstDeltaIsMissing(t *testing.T) {
	f := &opencodeV2Fixture{pages: []string{v2Page("hello world")}, events: `data: {"type":"session.text.delta","data":{"sessionID":"ses_fixture","assistantMessageID":"msg_final","ordinal":0,"delta":"world"}}

data: {"type":"session.text.ended","data":{"sessionID":"ses_fixture","assistantMessageID":"msg_final","ordinal":0,"text":"hello world"}}

`}
	var chunks strings.Builder
	result, err := v2Agent(f.server(t)).Run(context.Background(), RunOpts{CWD: t.TempDir(), Prompt: "work", OnChunk: func(text string) { chunks.WriteString(text) }})
	if err != nil {
		t.Fatal(err)
	}
	// The authoritative answer is unchanged by stream repair.
	if result.Text != "hello world" {
		t.Fatalf("wrong authoritative answer: %q", result.Text)
	}
	if chunks.String() != "hello world" {
		t.Fatalf("streamed progress did not recover the missing first delta: %q", chunks.String())
	}
}

func TestOpencodeV2_ReportsActivityWhileBufferingDeltas(t *testing.T) {
	activity := make(chan struct{}, 1)
	f := &opencodeV2Fixture{pages: []string{v2Page("hello world")}, wait: func(w http.ResponseWriter, _ *http.Request) {
		select {
		case <-activity:
		case <-time.After(time.Second):
		}
		w.WriteHeader(http.StatusNoContent)
	}, events: `data: {"type":"session.text.delta","data":{"sessionID":"ses_fixture","assistantMessageID":"msg_final","ordinal":0,"delta":"hello"}}

data: {"type":"session.text.delta","data":{"sessionID":"ses_fixture","assistantMessageID":"msg_final","ordinal":0,"delta":" world"}}

data: {"type":"session.text.ended","data":{"sessionID":"ses_fixture","assistantMessageID":"msg_final","ordinal":0,"text":"hello world"}}

`}
	a := v2Agent(f.server(t))
	var chunks strings.Builder
	var lifecycle []LifecycleEvent
	_, err := a.Run(context.Background(), RunOpts{CWD: t.TempDir(), Prompt: "work", OnChunk: func(text string) { chunks.WriteString(text) }, OnLifecycle: func(event LifecycleEvent) {
		if event.Phase == LifecyclePhaseActivity {
			activity <- struct{}{}
		}
		lifecycle = append(lifecycle, event)
	}})
	if err != nil {
		t.Fatal(err)
	}
	// The authoritative answer and displayed progress are complete.
	if chunks.String() != "hello world" {
		t.Fatalf("expected complete text after the end event: %q", chunks.String())
	}
	// Activity must be reported while deltas are buffered, before the end.
	var sawActivity bool
	for _, event := range lifecycle {
		if event.Phase == LifecyclePhaseActivity {
			sawActivity = true
		}
	}
	if !sawActivity {
		t.Fatal("expected LifecyclePhaseActivity while buffering deltas")
	}
}

func TestOpencodeV2_EmitsUnfinishedPartsInOriginalOrderFromCompleteText(t *testing.T) {
	// Two text parts stream without any session.text.ended, so the final
	// flush must emit them in ordinal order from the complete fetched text
	// rather than ranging over the unordered parts map.
	f := &opencodeV2Fixture{pages: []string{`{"data":[{"id":"msg_final","type":"assistant","content":[{"type":"text","text":"hello "},{"type":"text","text":"world"}],"tokens":{"input":12,"output":5}}],"cursor":{"next":null}}`},
		events: `data: {"type":"session.text.delta","data":{"sessionID":"ses_fixture","assistantMessageID":"msg_final","ordinal":0,"delta":"hello "}}

data: {"type":"session.text.delta","data":{"sessionID":"ses_fixture","assistantMessageID":"msg_final","ordinal":1,"delta":"world"}}

`}
	var chunks strings.Builder
	result, err := v2Agent(f.server(t)).Run(context.Background(), RunOpts{CWD: t.TempDir(), Prompt: "work", OnChunk: func(text string) { chunks.WriteString(text) }})
	if err != nil {
		t.Fatal(err)
	}
	if result.Text != "hello world" {
		t.Fatalf("wrong authoritative answer: %q", result.Text)
	}
	if chunks.String() != "hello world" {
		t.Fatalf("unfinished parts not emitted in original order from complete text: %q", chunks.String())
	}
}

func TestOpencodeV2_RedirectCannotReceiveThePrivateServerCredential(t *testing.T) {
	var forwarded atomic.Bool
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { forwarded.Store(true) }))
	defer destination.Close()
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Basic fixture-credential" {
			t.Error("owned server did not receive authentication")
		}
		w.Header().Set("Location", destination.URL)
		w.WriteHeader(http.StatusTemporaryRedirect)
		fmt.Fprint(w, "fixture-credential must not appear in errors")
	}))
	defer origin.Close()
	client := opencodeV2Client{authorization: "Basic fixture-credential"}
	err := client.json(context.Background(), http.MethodGet, origin.URL+"/api/info", nil, nil)
	if err == nil || forwarded.Load() || strings.Contains(err.Error(), "fixture-credential") {
		t.Fatalf("unsafe redirect or error disclosure: forwarded=%v err=%v", forwarded.Load(), err)
	}
}

func TestOpencodeV2_ProseRecovery(t *testing.T) {
	defer withFastBackoff(t)()
	const tool = `{"id":"msg_tool","type":"assistant","content":[{"type":"tool"}],"tokens":{"input":10}},`
	const prose = `{"id":"msg_prose","type":"assistant","content":[{"type":"text","text":"Investigating"}],"tokens":{"input":2}}`
	const first = tool + prose + `,{"id":"msg_idle1","type":"idle","outcome":"succeeded"}`
	const boundary = `,{"id":"msg_recover","type":"user"},`
	const idle = `,{"id":"msg_idle2","type":"idle","outcome":"succeeded"}`
	const valid = `{"id":"msg_result","type":"assistant","content":[{"type":"text","text":"{\"summary\":\"done\"}"}],"tokens":{"input":3}}`
	page := func(messages string) string { return `{"data":[` + messages + `],"cursor":{}}` }
	for _, tc := range []struct {
		name, reply string
		denyStatus  int
		wantErr     string
	}{
		{"recovered", boundary + valid, 0, ""},
		{"system and compaction", boundary + valid + `,{"id":"msg_system","type":"system"},{"id":"msg_compaction","type":"compaction"}`, 0, ""},
		{"tool before valid answer", boundary + strings.Replace(tool, "msg_tool", "msg_new", 1) + valid, 0, "recovery ran a tool"},
		{"prose again", boundary + `{"id":"msg_again","type":"assistant","content":[{"type":"text","text":"Still looking"}]}`, 0, "Still looking"},
		{"wrong schema", boundary + strings.Replace(valid, "summary", "wrong", 1), 0, "summary"},
		{"missing recovery prompt", "," + valid, 0, "prompt"},
		{"permission update failed", "", 503, "503"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &opencodeV2Fixture{pages: []string{page(first)}, denyStatus: tc.denyStatus,
				recoveryPages: []string{page(first + tc.reply + idle)}}
			result, err := v2Agent(f.server(t)).Run(context.Background(), RunOpts{CWD: t.TempDir(), Prompt: "original task", JSONSchema: json.RawMessage(`{"type":"object","required":["summary"]}`)})
			wantPrompts := 2
			if tc.denyStatus != 0 {
				wantPrompts = 1
			}
			if f.count("POST /api/session") != 1 || f.count("PATCH /api/session/ses_fixture") != 1 ||
				f.count("POST /api/session/ses_fixture/prompt") != wantPrompts ||
				f.count("POST /api/experimental/session/ses_fixture/wait") != wantPrompts ||
				f.count("DELETE /api/session/ses_fixture") != 1 {
				t.Fatalf("unexpected recovery lifecycle %v, err %v", f.calls, err)
			}
			if tc.wantErr != "" {
				if !IsStructuredOutputRejected(err) || !strings.Contains(err.Error(), "Investigating") {
					t.Fatalf("lost original rejection: %v", err)
				}
				if !opencodeReplayUnsafe(err) || !strings.Contains(err.Error(), tc.wantErr) || (result != nil && result.Output != nil) {
					t.Fatalf("expected %q failure, got %+v, %v", tc.wantErr, result, err)
				}
				return
			}
			if err != nil || result == nil || string(result.Output) != `{"summary":"done"}` || result.Usage.InputTokens != 15 {
				t.Fatalf("wrong recovered result or usage: %+v, %v", result, err)
			}
		})
	}
}

func TestOpencodeV2_MissingRecoveryPromptReportsBothTurnsUsage(t *testing.T) {
	defer withFastBackoff(t)()
	const page = `{"data":[{"id":"msg_tool","type":"assistant","content":[{"type":"tool"}],"tokens":{"input":10}},{"id":"msg_prose","type":"assistant","content":[{"type":"text","text":"Investigating"}],"tokens":{"input":2}}],"cursor":{}}`
	// The wait response is held until the stream's tokens, which precede this
	// text, have been read. Otherwise the turn could end before reading them.
	streamed := make(chan struct{}, 2)
	f := &opencodeV2Fixture{pages: []string{page}, recoveryPages: []string{page},
		events: `data: {"type":"session.step.ended","data":{"sessionID":"ses_fixture","assistantMessageID":"msg_result","tokens":{"input":7}}}

data: {"type":"session.text.ended","data":{"sessionID":"ses_fixture","assistantMessageID":"msg_result","ordinal":0,"text":"stream marker"}}

`,
		wait: func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-streamed:
				w.WriteHeader(http.StatusNoContent)
			case <-time.After(10 * time.Second):
				http.Error(w, "stream events were never read", http.StatusGatewayTimeout)
			}
		}}
	result, err := v2Agent(f.server(t)).Run(context.Background(), RunOpts{
		CWD: t.TempDir(), Prompt: "original task", JSONSchema: json.RawMessage(`{"type":"object","required":["summary"]}`),
		OnChunk: func(text string) {
			if strings.Contains(text, "stream marker") {
				streamed <- struct{}{}
			}
		},
	})
	if !IsStructuredOutputRejected(err) || !strings.Contains(err.Error(), "missing recovery prompt") {
		t.Fatalf("expected the original rejection with the missing recovery prompt, got %v", err)
	}
	// 10 + 2 from the first turn's messages, 7 from the recovery's stream.
	if result == nil || !result.UsageReported || result.Usage.InputTokens != 19 {
		t.Fatalf("expected both turns' usage (19 input tokens), got %+v", result)
	}
}
