package bitbucket

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestParseRepoRefRejectsLookalikeHosts(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		wantErr string
	}{
		{
			name:    "rejects lookalike host",
			raw:     "https://bitbucket.org.evil.example/workspace/repo.git",
			wantErr: `unsupported Bitbucket host "bitbucket.org.evil.example"`,
		},
		{
			name: "accepts exact host",
			raw:  "https://bitbucket.org/workspace/repo.git",
		},
		{
			name: "accepts subdomain host",
			raw:  "https://foo.bitbucket.org/workspace/repo.git",
		},
		{
			name: "accepts scp-style exact host",
			raw:  "git@bitbucket.org:workspace/repo.git",
		},
		{
			name: "accepts scp-style ssh subdomain host",
			raw:  "git@ssh.bitbucket.org:workspace/repo.git",
		},
		{
			name:    "rejects scp-style lookalike host",
			raw:     "git@bitbucket.org.evil.example:workspace/repo.git",
			wantErr: `unsupported Bitbucket host "bitbucket.org.evil.example"`,
		},
		{
			name:    "rejects scp-style lookalike suffix host",
			raw:     "git@evilbitbucket.org:workspace/repo.git",
			wantErr: `unsupported Bitbucket host "evilbitbucket.org"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo, err := ParseRepoRef(tt.raw)
			if tt.wantErr != "" {
				if err == nil {
					t.Fatal("expected error")
				}
				if err.Error() != tt.wantErr {
					t.Fatalf("error = %q, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseRepoRef returned error: %v", err)
			}
			if repo != (RepoRef{Workspace: "workspace", RepoSlug: "repo"}) {
				t.Fatalf("repo = %#v, want workspace/repo", repo)
			}
		})
	}
}

func TestListPRStatusesFollowsPagination(t *testing.T) {
	repo := RepoRef{Workspace: "test", RepoSlug: "repo"}
	var pageCalls int

	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/2.0/repositories/test/repo/pullrequests/42/statuses" {
			t.Fatalf("path = %q, want %q", r.URL.Path, "/2.0/repositories/test/repo/pullrequests/42/statuses")
		}
		if got := r.URL.Query().Get("sort"); got != "-created_on" {
			t.Fatalf("sort = %q, want -created_on", got)
		}
		pageCalls++
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Query().Get("page") {
		case "", "1":
			_, _ = w.Write([]byte(`{"values":[{"name":"build","state":"SUCCESSFUL"}],"next":"` + server.URL + `/2.0/repositories/test/repo/pullrequests/42/statuses?sort=-created_on&page=2"}`))
		case "2":
			_, _ = w.Write([]byte(`{"values":[{"name":"tests","state":"FAILED"}]}`))
		default:
			t.Fatalf("unexpected page query %q", r.URL.RawQuery)
		}
	}))
	defer server.Close()

	client := &Client{
		baseURL: server.URL,
		email:   "test@example.com",
		token:   "token",
		httpClient: &http.Client{
			Timeout: time.Second,
		},
	}

	statuses, err := client.ListPRStatuses(context.Background(), repo, 42)
	if err != nil {
		t.Fatal(err)
	}
	if len(statuses) != 2 {
		t.Fatalf("len(statuses) = %d, want 2", len(statuses))
	}
	if statuses[0].Name != "build" || statuses[1].Name != "tests" {
		t.Fatalf("statuses = %#v, want build then tests", statuses)
	}
	if pageCalls != 2 {
		t.Fatalf("pageCalls = %d, want 2", pageCalls)
	}
}

func TestListPRStatusesRejectsCrossOriginPagination(t *testing.T) {
	repo := RepoRef{Workspace: "test", RepoSlug: "repo"}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"values":[{"name":"build","state":"SUCCESSFUL"}],"next":"https://evil.example/2.0/repositories/test/repo/pullrequests/42/statuses?page=2"}`)
	}))
	defer server.Close()

	client := &Client{
		baseURL: server.URL,
		email:   "test@example.com",
		token:   "token",
		httpClient: &http.Client{
			Timeout: time.Second,
		},
	}

	_, err := client.ListPRStatuses(context.Background(), repo, 42)
	if err == nil {
		t.Fatal("expected cross-origin pagination to fail")
	}
	if !strings.Contains(err.Error(), "cross-origin") {
		t.Fatalf("error = %q, want cross-origin validation failure", err)
	}
}

func TestFindOpenPRBySourceAndDestinationBranchFiltersSourceRepo(t *testing.T) {
	repo := RepoRef{Workspace: "test", RepoSlug: "repo"}
	var gotQ string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/2.0/repositories/test/repo/pullrequests" {
			t.Fatalf("path = %q, want %q", r.URL.Path, "/2.0/repositories/test/repo/pullrequests")
		}
		gotQ = r.URL.Query().Get("q")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"values":[{"id":42,"links":{"html":{"href":"https://bitbucket.org/test/repo/pull-requests/42"}}}]}`))
	}))
	defer server.Close()

	client := &Client{
		baseURL: server.URL,
		email:   "test@example.com",
		token:   "token",
		httpClient: &http.Client{
			Timeout: time.Second,
		},
	}

	pr, err := client.FindOpenPRBySourceBranch(context.Background(), repo, "feature", "main")
	if err != nil {
		t.Fatal(err)
	}
	if pr == nil || pr.ID != 42 {
		t.Fatalf("pr = %#v, want id 42", pr)
	}
	if gotQ != `source.branch.name="feature" AND source.repository.full_name="test/repo" AND destination.branch.name="main" AND state="OPEN"` {
		t.Fatalf("q = %q, want source repo and destination branch filters", gotQ)
	}
}

func TestFindOpenPRBySourceBranchCanonicalizesForeignHTMLLink(t *testing.T) {
	repo := RepoRef{Workspace: "test", RepoSlug: "repo"}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"values":[{"id":42,"links":{"html":{"href":"https://bitbucket.org/other/repo/pull-requests/99"}}}]}`))
	}))
	defer server.Close()

	client := &Client{
		baseURL: server.URL,
		email:   "test@example.com",
		token:   "token",
		httpClient: &http.Client{
			Timeout: time.Second,
		},
	}

	pr, err := client.FindOpenPRBySourceBranch(context.Background(), repo, "feature", "main")
	if err != nil {
		t.Fatal(err)
	}
	if pr == nil || pr.ID != 42 {
		t.Fatalf("pr = %#v, want id 42", pr)
	}
	if pr.URL != "https://bitbucket.org/test/repo/pull-requests/42" {
		t.Fatalf("pr.URL = %q, want configured canonical URL", pr.URL)
	}
}

func TestFindOpenPRBySourceBranchRejectsInvalidResponse(t *testing.T) {
	repo := RepoRef{Workspace: "test", RepoSlug: "repo"}

	for _, tc := range []struct {
		name     string
		response string
	}{
		{name: "null", response: "null"},
		{name: "missing values", response: `{}`},
		{name: "trailing data", response: `{"values":[]}garbage`},
		{name: "missing identity", response: `{"values":[{}]}`},
		{
			name:     "later missing identity",
			response: `{"values":[{"id":42,"links":{"html":{"href":"https://bitbucket.org/test/repo/pull-requests/42"}}},{}]}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tc.response))
			}))
			defer server.Close()

			client := &Client{
				baseURL: server.URL,
				email:   "test@example.com",
				token:   "token",
				httpClient: &http.Client{
					Timeout: time.Second,
				},
			}

			pr, err := client.FindOpenPRBySourceBranch(context.Background(), repo, "feature", "main")
			if err == nil {
				t.Fatal("FindOpenPRBySourceBranch() error = nil, want response error")
			}
			if !strings.Contains(err.Error(), "Bitbucket") {
				t.Fatalf("FindOpenPRBySourceBranch() error = %v, want provider parse context", err)
			}
			if pr != nil {
				t.Fatalf("FindOpenPRBySourceBranch() = %#v, want nil", pr)
			}
		})
	}
}

func TestCreatePRSetsDraftFieldWhenRequested(t *testing.T) {
	repo := RepoRef{Workspace: "test", RepoSlug: "repo"}

	tests := []struct {
		name      string
		draft     bool
		wantField bool
	}{
		{name: "draft", draft: true, wantField: true},
		{name: "not draft", draft: false, wantField: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotBody map[string]any
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != "/2.0/repositories/test/repo/pullrequests" {
					t.Fatalf("request = %s %q, want POST pullrequests", r.Method, r.URL.Path)
				}
				if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
					t.Fatalf("decode body: %v", err)
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"id":7,"links":{"html":{"href":"https://bitbucket.org/test/repo/pull-requests/7"}}}`))
			}))
			defer server.Close()

			client := &Client{
				baseURL:    server.URL,
				email:      "test@example.com",
				token:      "token",
				httpClient: &http.Client{Timeout: time.Second},
			}

			pr, err := client.CreatePR(context.Background(), repo, "feature", "main", "title", "body", tt.draft)
			if err != nil {
				t.Fatal(err)
			}
			if pr == nil || pr.ID != 7 {
				t.Fatalf("pr = %#v, want id 7", pr)
			}
			_, gotField := gotBody["draft"]
			if gotField != tt.wantField {
				t.Fatalf("body draft field present = %v, want %v (body=%v)", gotField, tt.wantField, gotBody)
			}
			if tt.wantField && gotBody["draft"] != true {
				t.Fatalf("body draft = %v, want true", gotBody["draft"])
			}
		})
	}
}

func TestListPipelinesByCommitFollowsPagination(t *testing.T) {
	repo := RepoRef{Workspace: "test", RepoSlug: "repo"}
	var pageCalls int

	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/2.0/repositories/test/repo/pipelines" {
			t.Fatalf("path = %q, want %q", r.URL.Path, "/2.0/repositories/test/repo/pipelines")
		}
		if got := r.URL.Query().Get("target.commit.hash"); got != "abc123" {
			t.Fatalf("target.commit.hash = %q, want abc123", got)
		}
		if got := r.URL.Query().Get("sort"); got != "-created_on" {
			t.Fatalf("sort = %q, want -created_on", got)
		}
		pageCalls++
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Query().Get("page") {
		case "", "1":
			_, _ = w.Write([]byte(`{"values":[{"uuid":"{first}"}],"next":"` + server.URL + `/2.0/repositories/test/repo/pipelines?target.commit.hash=abc123&sort=-created_on&page=2"}`))
		case "2":
			_, _ = w.Write([]byte(`{"values":[{"uuid":"{second}"}]}`))
		default:
			t.Fatalf("unexpected page query %q", r.URL.RawQuery)
		}
	}))
	defer server.Close()

	client := &Client{
		baseURL: server.URL,
		email:   "test@example.com",
		token:   "token",
		httpClient: &http.Client{
			Timeout: time.Second,
		},
	}

	pipelines, err := client.ListPipelinesByCommit(context.Background(), repo, "abc123")
	if err != nil {
		t.Fatal(err)
	}
	if len(pipelines) != 2 {
		t.Fatalf("len(pipelines) = %d, want 2", len(pipelines))
	}
	if pipelines[0].UUID != "{first}" || pipelines[1].UUID != "{second}" {
		t.Fatalf("pipelines = %#v, want first then second", pipelines)
	}
	if pageCalls != 2 {
		t.Fatalf("pageCalls = %d, want 2", pageCalls)
	}
}

func TestListPipelineStepsFollowsPagination(t *testing.T) {
	repo := RepoRef{Workspace: "test", RepoSlug: "repo"}
	var pageCalls int

	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/2.0/repositories/test/repo/pipelines/{pipe}/steps" {
			t.Fatalf("path = %q, want %q", r.URL.Path, "/2.0/repositories/test/repo/pipelines/{pipe}/steps")
		}
		pageCalls++
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Query().Get("page") {
		case "", "1":
			_, _ = w.Write([]byte(`{"values":[{"uuid":"{step-1}"}],"next":"` + server.URL + `/2.0/repositories/test/repo/pipelines/%7Bpipe%7D/steps?page=2"}`))
		case "2":
			_, _ = w.Write([]byte(`{"values":[{"uuid":"{step-2}","state":{"result":{"name":"FAILED"}}}]}`))
		default:
			t.Fatalf("unexpected page query %q", r.URL.RawQuery)
		}
	}))
	defer server.Close()

	client := &Client{
		baseURL: server.URL,
		email:   "test@example.com",
		token:   "token",
		httpClient: &http.Client{
			Timeout: time.Second,
		},
	}

	steps, err := client.ListPipelineSteps(context.Background(), repo, "{pipe}")
	if err != nil {
		t.Fatal(err)
	}
	if len(steps) != 2 {
		t.Fatalf("len(steps) = %d, want 2", len(steps))
	}
	if steps[0].UUID != "{step-1}" || steps[1].UUID != "{step-2}" {
		t.Fatalf("steps = %#v, want step-1 then step-2", steps)
	}
	if pageCalls != 2 {
		t.Fatalf("pageCalls = %d, want 2", pageCalls)
	}
}

func TestGetStepLogCapsResponseToTail(t *testing.T) {
	repo := RepoRef{Workspace: "test", RepoSlug: "repo"}
	const maxLogBytes = 32 * 1024
	prefix := strings.Repeat("a", 4096)
	tail := strings.Repeat("z", maxLogBytes)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/2.0/repositories/test/repo/pipelines/{pipe}/steps/{step}/log" {
			t.Fatalf("path = %q, want %q", r.URL.Path, "/2.0/repositories/test/repo/pipelines/{pipe}/steps/{step}/log")
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(prefix)+len(tail)))
		_, _ = w.Write([]byte(prefix + tail))
	}))
	defer server.Close()

	client := &Client{
		baseURL: server.URL,
		email:   "test@example.com",
		token:   "token",
		httpClient: &http.Client{
			Timeout: time.Second,
		},
	}

	logOutput, err := client.GetStepLog(context.Background(), repo, "{pipe}", "{step}")
	if err != nil {
		t.Fatal(err)
	}
	if len(logOutput) != maxLogBytes {
		t.Fatalf("len(logOutput) = %d, want %d", len(logOutput), maxLogBytes)
	}
	if logOutput != tail {
		t.Fatalf("logOutput did not keep the expected tail")
	}
}

func TestPullRequestDecodesDestinationBranchName(t *testing.T) {
	t.Parallel()
	repo := RepoRef{Workspace: "test", RepoSlug: "repo"}

	tests := []struct {
		name     string
		prJSON   string
		wantBase string
	}{
		{
			name:     "destination branch populated",
			prJSON:   `{"id":42,"state":"OPEN","destination":{"branch":{"name":"epic/feature"}},"links":{"html":{"href":"https://bitbucket.org/test/repo/pull-requests/42"}}}`,
			wantBase: "epic/feature",
		},
		{
			name:     "destination branch trimmed",
			prJSON:   `{"id":42,"state":"OPEN","destination":{"branch":{"name":"  develop \t\n"}},"links":{"html":{"href":"https://bitbucket.org/test/repo/pull-requests/42"}}}`,
			wantBase: "develop",
		},
		{
			name:     "missing destination",
			prJSON:   `{"id":42,"state":"OPEN","links":{"html":{"href":"https://bitbucket.org/test/repo/pull-requests/42"}}}`,
			wantBase: "",
		},
		{
			name:     "empty destination branch",
			prJSON:   `{"id":42,"state":"OPEN","destination":{"branch":{"name":"   "}},"links":{"html":{"href":"https://bitbucket.org/test/repo/pull-requests/42"}}}`,
			wantBase: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch {
				case r.Method == http.MethodGet && r.URL.Path == "/2.0/repositories/test/repo/pullrequests":
					_, _ = fmt.Fprintf(w, `{"values":[%s]}`, tt.prJSON)
				case r.Method == http.MethodGet && r.URL.Path == "/2.0/repositories/test/repo/pullrequests/42":
					_, _ = w.Write([]byte(tt.prJSON))
				case r.Method == http.MethodPost && r.URL.Path == "/2.0/repositories/test/repo/pullrequests":
					_, _ = w.Write([]byte(tt.prJSON))
				case r.Method == http.MethodPut && r.URL.Path == "/2.0/repositories/test/repo/pullrequests/42":
					_, _ = w.Write([]byte(tt.prJSON))
				default:
					t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
				}
			}))
			defer server.Close()

			client := &Client{
				baseURL:    server.URL,
				email:      "test@example.com",
				token:      "token",
				httpClient: &http.Client{Timeout: time.Second},
			}

			found, err := client.FindOpenPRBySourceBranch(context.Background(), repo, "feature", "")
			if err != nil {
				t.Fatalf("FindOpenPRBySourceBranch() error = %v", err)
			}
			if found == nil || found.BaseBranch != tt.wantBase {
				t.Fatalf("FindOpenPRBySourceBranch().BaseBranch = %#v, want %q", found, tt.wantBase)
			}

			got, err := client.GetPR(context.Background(), repo, 42)
			if err != nil {
				t.Fatalf("GetPR() error = %v", err)
			}
			if got == nil || got.BaseBranch != tt.wantBase {
				t.Fatalf("GetPR().BaseBranch = %#v, want %q", got, tt.wantBase)
			}

			created, err := client.CreatePR(context.Background(), repo, "feature", "main", "title", "body", false)
			if err != nil {
				t.Fatalf("CreatePR() error = %v", err)
			}
			if created == nil || created.BaseBranch != tt.wantBase {
				t.Fatalf("CreatePR().BaseBranch = %#v, want %q", created, tt.wantBase)
			}

			updated, err := client.UpdatePR(context.Background(), repo, 42, "title", "body")
			if err != nil {
				t.Fatalf("UpdatePR() error = %v", err)
			}
			if updated == nil || updated.BaseBranch != tt.wantBase {
				t.Fatalf("UpdatePR().BaseBranch = %#v, want %q", updated, tt.wantBase)
			}
		})
	}
}
