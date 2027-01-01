package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"
)

// ghStatefulPR is one pull request the stateful gh stub remembers, keyed by
// its head branch. The body is exactly what the pipeline last wrote, so a
// later `gh pr view --json body` reads it back the way a real forge would.
type ghStatefulPR struct {
	Number int    `json:"number"`
	URL    string `json:"url"`
	Title  string `json:"title"`
	Body   string `json:"body"`
	Base   string `json:"base"`
	Head   string `json:"head"`
	State  string `json:"state"`
}

type ghStatefulState struct {
	PRs map[string]*ghStatefulPR `json:"prs"`
}

// runGhStatefulPRStub is a tiny in-file GitHub: PRs persist across gh calls
// in $FAKEAGENT_GH_STATE (a JSON file the e2e test may also edit, standing in
// for an author editing the PR description on the forge). It implements only
// the PR surface the pipeline drives: auth status, pr list/create/edit/view,
// and pr checks (always empty).
func runGhStatefulPRStub(args []string) int {
	var stdin string
	if hasArgValue(args, "--body-file", "-") || hasArgValue(args, "--input", "-") {
		data, _ := io.ReadAll(os.Stdin)
		stdin = string(data)
	}
	recordGhStatefulInvocation(args, stdin)

	statePath := os.Getenv("FAKEAGENT_GH_STATE")
	if statePath == "" {
		fmt.Fprintln(os.Stderr, "fakeagent gh stateful-pr: FAKEAGENT_GH_STATE is required")
		return 1
	}
	state, err := loadGhStatefulState(statePath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "fakeagent gh stateful-pr: %v\n", err)
		return 1
	}
	repo := os.Getenv("FAKEAGENT_GH_PARENT")
	if repo == "" {
		repo = "example/repo"
	}

	if len(args) >= 2 && args[0] == "auth" && args[1] == "status" {
		return 0
	}
	if len(args) >= 1 && args[0] == "api" && hasArgValue(args, "--method", "PATCH") && hasArgValue(args, "--input", "-") {
		// REST PR content update (`gh api --method PATCH repos/<slug>/pulls/<n>`),
		// the call the GitHub provider uses instead of `gh pr edit`.
		return state.patchPR(statePath, args, stdin)
	}
	if len(args) > 0 && args[0] == "api" {
		if target, number, ok := ghPullEndpoint(args); ok {
			for _, pr := range state.PRs {
				if pr.Number == number {
					return writeGhPullProof(target, target, pr.Head, ghStatefulHeadOID(target, pr.Head), pr.Number, pr.URL, pr.State)
				}
			}
			fmt.Fprintln(os.Stderr, "no pull request for proof read")
			return 1
		}
	}
	if len(args) >= 1 && args[0] == "api" && slices.Contains(args, "graphql") {
		// The forge has no workflow runs or review threads, and no checks unless
		// $FAKEAGENT_GH_CHECKS names a file of them.
		query := ""
		for _, arg := range args {
			if strings.HasPrefix(arg, "query=") {
				query = arg
			}
		}
		switch {
		case strings.Contains(query, "statusCheckRollup"):
			return writeGhStatefulRollup()
		case strings.Contains(query, "reviewThreads"):
			fmt.Println(`{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[],"pageInfo":{"hasNextPage":false,"endCursor":""}}}}}}`)
			return 0
		}
	}
	if len(args) >= 1 && args[0] == "api" && slices.ContainsFunc(args, func(arg string) bool { return strings.HasSuffix(arg, "/actions/runs") }) {
		fmt.Println(`[{"total_count":0,"workflow_runs":[]}]`)
		return 0
	}
	if len(args) < 2 || args[0] != "pr" {
		fmt.Fprintf(os.Stderr, "fakeagent gh stateful-pr: subcommand not implemented: %v\n", args)
		return 1
	}
	switch args[1] {
	case "list":
		head := argAfter(args, "--head")
		out := []map[string]any{}
		if pr := state.PRs[head]; pr != nil && pr.State == "OPEN" {
			out = append(out, map[string]any{
				"number":              pr.Number,
				"url":                 pr.URL,
				"baseRefName":         pr.Base,
				"headRefName":         pr.Head,
				"headRepositoryOwner": map[string]string{"login": strings.Split(repo, "/")[0]},
			})
		}
		data, _ := json.Marshal(out)
		fmt.Println(string(data))
		return 0
	case "create":
		head := argAfter(args, "--head")
		if i := strings.LastIndex(head, ":"); i >= 0 {
			head = head[i+1:]
		}
		number := 100 + len(state.PRs)
		pr := &ghStatefulPR{
			Number: number,
			URL:    fmt.Sprintf("https://github.com/%s/pull/%d", repo, number),
			Title:  argAfter(args, "--title"),
			Body:   stdin,
			Base:   argAfter(args, "--base"),
			Head:   head,
			State:  "OPEN",
		}
		state.PRs[head] = pr
		if err := saveGhStatefulState(statePath, state); err != nil {
			fmt.Fprintf(os.Stderr, "fakeagent gh stateful-pr: %v\n", err)
			return 1
		}
		fmt.Println(pr.URL)
		return 0
	case "edit", "view", "checks":
	default:
		fmt.Fprintf(os.Stderr, "fakeagent gh stateful-pr: subcommand not implemented: %v\n", args)
		return 1
	}

	pr := state.lookup(args)
	if pr == nil {
		fmt.Fprintf(os.Stderr, "no pull requests found for %v\n", args)
		return 1
	}
	switch args[1] {
	case "checks":
		fmt.Println("[]")
		return 0
	case "edit":
		if title := argAfter(args, "--title"); title != "" {
			pr.Title = title
		}
		if base := argAfter(args, "--base"); base != "" {
			pr.Base = base
		}
		if hasArgValue(args, "--body-file", "-") {
			pr.Body = stdin
		}
		if err := saveGhStatefulState(statePath, state); err != nil {
			fmt.Fprintf(os.Stderr, "fakeagent gh stateful-pr: %v\n", err)
			return 1
		}
		fmt.Println(pr.URL)
		return 0
	}
	// view
	fields := map[string]any{
		"number":      pr.Number,
		"url":         pr.URL,
		"title":       pr.Title,
		"body":        pr.Body,
		"state":       pr.State,
		"baseRefName": pr.Base,
		"headRefName": pr.Head,
		"mergeable":   "MERGEABLE",
		"headRefOid":  ghStatefulHeadOID(repo, pr.Head),
	}
	if readPath := os.Getenv("FAKEAGENT_GH_LAZY_MERGEABILITY"); readPath != "" && argAfter(args, "--jq") == `.mergeable + " " + .mergeStateStatus` {
		// GitHub computes mergeability on request: the first read starts it.
		if _, err := os.Stat(readPath); err != nil {
			if err := os.WriteFile(readPath, nil, 0o644); err != nil {
				fmt.Fprintf(os.Stderr, "fakeagent gh stateful-pr: %v\n", err)
				return 1
			}
			fmt.Println("UNKNOWN UNKNOWN")
			return 0
		}
		fmt.Println("MERGEABLE CLEAN")
		return 0
	}
	if jq := argAfter(args, "--jq"); strings.HasPrefix(jq, ".") {
		if value, ok := fields[strings.TrimPrefix(jq, ".")]; ok {
			fmt.Println(value)
			return 0
		}
		fmt.Fprintf(os.Stderr, "fakeagent gh stateful-pr: unsupported --jq %q\n", jq)
		return 1
	}
	out := map[string]any{}
	for _, name := range strings.Split(argAfter(args, "--json"), ",") {
		if value, ok := fields[name]; ok {
			out[name] = value
		}
	}
	data, _ := json.Marshal(out)
	fmt.Println(string(data))
	return 0
}

// writeGhStatefulRollup answers the commit check rollup with the GraphQL
// context nodes in the $FAKEAGENT_GH_CHECKS file, which a test may rewrite
// between runs, or with no rollup when it is unset.
func writeGhStatefulRollup() int {
	nodes := []byte("")
	if path := os.Getenv("FAKEAGENT_GH_CHECKS"); path != "" {
		var err error
		if nodes, err = os.ReadFile(path); err != nil {
			fmt.Fprintf(os.Stderr, "fakeagent gh stateful-pr: %v\n", err)
			return 1
		}
	}
	rollup := "null"
	if len(nodes) > 0 {
		rollup = fmt.Sprintf(`{"contexts":{"nodes":%s,"pageInfo":{"hasNextPage":false,"endCursor":""}}}`, strings.TrimSpace(string(nodes)))
	}
	fmt.Printf("{\"data\":{\"repository\":{\"object\":{\"statusCheckRollup\":%s}}}}\n", rollup)
	return 0
}

func ghPullEndpoint(args []string) (string, int, bool) {
	for _, arg := range args {
		parts := strings.Split(arg, "/")
		if len(parts) != 5 || parts[0] != "repos" || parts[3] != "pulls" {
			continue
		}
		number, err := strconv.Atoi(parts[4])
		if err == nil && number > 0 {
			return parts[1] + "/" + parts[2], number, true
		}
	}
	return "", 0, false
}

func writeGhPullProof(repo, source, branch, head string, number int, url, state string) int {
	err := json.NewEncoder(os.Stdout).Encode(map[string]any{
		"number": number, "html_url": url, "state": strings.ToLower(state), "merged": state == "MERGED",
		"base": map[string]any{"repo": map[string]string{"full_name": repo}},
		"head": map[string]any{"ref": branch, "sha": head, "repo": map[string]any{"full_name": source, "owner": map[string]string{"login": strings.Split(source, "/")[0]}}},
	})
	if err != nil {
		return 1
	}
	return 0
}

// lookup resolves `gh pr <verb> <selector>` where the selector is a PR number
// or URL.
// patchPR applies the JSON document streamed to a REST pulls PATCH to the PR the
// endpoint names, replacing the title only when the document carries one.
func (s *ghStatefulState) patchPR(statePath string, args []string, stdin string) int {
	var pr *ghStatefulPR
	for _, arg := range args {
		if i := strings.LastIndex(arg, "/pulls/"); i >= 0 && strings.HasPrefix(arg, "repos/") {
			if number, err := strconv.Atoi(arg[i+len("/pulls/"):]); err == nil {
				for _, candidate := range s.PRs {
					if candidate.Number == number {
						pr = candidate
					}
				}
			}
		}
	}
	if pr == nil {
		fmt.Fprintf(os.Stderr, "no pull request found for %v\n", args)
		return 1
	}
	var payload struct {
		Title *string `json:"title"`
		Body  *string `json:"body"`
	}
	if err := json.Unmarshal([]byte(stdin), &payload); err != nil {
		fmt.Fprintf(os.Stderr, "fakeagent gh stateful-pr: invalid PATCH body: %v\n", err)
		return 1
	}
	if payload.Title != nil {
		pr.Title = *payload.Title
	}
	if payload.Body != nil {
		pr.Body = *payload.Body
	}
	if err := saveGhStatefulState(statePath, s); err != nil {
		fmt.Fprintf(os.Stderr, "fakeagent gh stateful-pr: %v\n", err)
		return 1
	}
	fmt.Println("{}")
	return 0
}

func (s *ghStatefulState) lookup(args []string) *ghStatefulPR {
	if len(args) < 3 {
		return nil
	}
	selector := args[2]
	for _, pr := range s.PRs {
		if selector == pr.URL || selector == strconv.Itoa(pr.Number) {
			return pr
		}
	}
	return nil
}

// ghStatefulHeadOID reads the PR head from the forge's git remote (the e2e
// harness rewrites the github.com URL to its local upstream).
func ghStatefulHeadOID(repo, head string) string {
	out, err := exec.Command("git", "ls-remote", "https://github.com/"+repo+".git", "refs/heads/"+head).Output()
	if err != nil {
		return ""
	}
	fields := strings.Fields(string(out))
	if len(fields) == 0 {
		return ""
	}
	return fields[0]
}

func loadGhStatefulState(path string) (*ghStatefulState, error) {
	state := &ghStatefulState{PRs: map[string]*ghStatefulPR{}}
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return state, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, state); err != nil {
		return nil, fmt.Errorf("parse state: %w", err)
	}
	if state.PRs == nil {
		state.PRs = map[string]*ghStatefulPR{}
	}
	return state, nil
}

func saveGhStatefulState(path string, state *ghStatefulState) error {
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func recordGhStatefulInvocation(args []string, body string) {
	logPath := os.Getenv("FAKEAGENT_GH_LOG")
	if logPath == "" {
		return
	}
	f, err := os.OpenFile(logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	_ = json.NewEncoder(f).Encode(ghStubInvocation{
		Time: time.Now().Format(time.RFC3339Nano),
		Args: append([]string(nil), args...),
		Head: argAfter(args, "--head"),
		Base: argAfter(args, "--base"),
		Body: body,
		Env:  loggedEnv(),
	})
}
