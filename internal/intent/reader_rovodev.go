package intent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// RovoDevReaderName is the agent name used in cache keys and DB rows.
const RovoDevReaderName = "rovodev"

// rovodevReader reads Atlassian Rovo Dev session JSON files from
// ~/.rovo/sessions/<session-id>/ (Rovo CLI) and ~/.rovodev/sessions/<session-id>/
// (Rovo Dev CLI, which Rovo CLI replaces). Both CLIs write the same layout.
type rovodevReader struct{}

// NewRovoDevReader returns a Reader for Rovo Dev transcripts.
func NewRovoDevReader() Reader { return &rovodevReader{} }

func (r *rovodevReader) Name() string { return RovoDevReaderName }

func (r *rovodevReader) Discover(ctx context.Context, opts DiscoverOpts) ([]*Session, error) {
	home, err := resolveHome(opts.HomeDir)
	if err != nil {
		return nil, err
	}
	var sessionDirs []string
	var rootErr error
	for _, configDir := range []string{".rovo", ".rovodev"} {
		root := filepath.Join(home, configDir, "sessions")
		entries, err := os.ReadDir(root)
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				rootErr = errors.Join(rootErr, fmt.Errorf("rovodev sessions: %w", err))
			}
			continue
		}
		for _, dir := range entries {
			if dir.IsDir() {
				sessionDirs = append(sessionDirs, filepath.Join(root, dir.Name()))
			}
		}
	}
	// A folder that can't be read must not hide the other folder's sessions.
	if rootErr != nil && len(sessionDirs) == 0 {
		return nil, rootErr
	}

	matcher := newRepoMatcher(ctx, opts.OriginCWD)
	var out []*Session
	// Moving to Rovo CLI copies ~/.rovodev/sessions into ~/.rovo/sessions, so
	// one session id can be in both roots; keep the most recently written copy.
	seen := map[string]int{}

	for _, sessionDir := range sessionDirs {
		id := filepath.Base(sessionDir)
		ctxPath := filepath.Join(sessionDir, "session_context.json")
		info, err := os.Stat(ctxPath)
		if err != nil {
			continue
		}
		modTime := info.ModTime()
		if !opts.WindowStart.IsZero() && modTime.Before(opts.WindowStart) {
			continue
		}
		if !opts.WindowEnd.IsZero() && modTime.After(opts.WindowEnd.Add(time.Hour)) {
			continue
		}
		if i, ok := seen[id]; ok && !modTime.After(out[i].LastActivity) {
			continue
		}
		workspace := rovodevWorkspace(sessionDir)
		if workspace == "" || !matcher.matches(ctx, workspace) {
			continue
		}
		s := &Session{
			AgentName:     RovoDevReaderName,
			SessionID:     id,
			CWD:           workspace,
			LastActivity:  modTime,
			LastMsgKey:    modTime.UTC().Format(time.RFC3339Nano),
			startedAtPath: sessionDir,
		}
		if i, ok := seen[id]; ok {
			out[i] = s
			continue
		}
		seen[id] = len(out)
		out = append(out, s)
	}
	return out, nil
}

func (r *rovodevReader) Load(_ context.Context, s *Session) error {
	if s.startedAtPath == "" {
		return fmt.Errorf("rovodev: missing session path")
	}
	ctxPath := filepath.Join(s.startedAtPath, "session_context.json")
	data, err := os.ReadFile(ctxPath)
	if err != nil {
		return fmt.Errorf("rovodev read: %w", err)
	}
	// message_history is a pydantic-ai message list: requests hold user
	// prompts and tool results, responses hold text, thinking and tool calls.
	var doc struct {
		MessageHistory []struct {
			Kind      string `json:"kind"`
			Timestamp string `json:"timestamp"`
			Parts     []struct {
				PartKind string          `json:"part_kind"`
				Content  json.RawMessage `json:"content"`
				Args     json.RawMessage `json:"args"`
			} `json:"parts"`
		} `json:"message_history"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return fmt.Errorf("rovodev parse: %w", err)
	}
	for _, m := range doc.MessageHistory {
		var texts, toolPaths []string
		for _, p := range m.Parts {
			switch {
			case m.Kind == "request" && p.PartKind == "user-prompt":
				if text := rovodevPartText(p.Content); text != "" && !isRovoDevSyntheticUserText(text) {
					texts = append(texts, text)
				}
			case m.Kind == "response" && p.PartKind == "text":
				if text := rovodevPartText(p.Content); text != "" {
					texts = append(texts, text)
				}
			case m.Kind == "response" && p.PartKind == "tool-call":
				toolPaths = append(toolPaths, rovodevToolPaths(p.Args)...)
			}
		}
		text := strings.Join(texts, "\n\n")
		if text == "" && len(toolPaths) == 0 {
			continue
		}
		role := RoleUser
		if m.Kind == "response" {
			role = RoleAssistant
		}
		ts, _ := time.Parse(time.RFC3339Nano, m.Timestamp)
		s.Messages = append(s.Messages, Message{
			Role:      role,
			Text:      text,
			FilePaths: append(scanFilePathsInText(text), toolPaths...),
			Timestamp: ts,
		})
	}
	return nil
}

// rovodevWorkspace reads the session's workspace path from the small
// metadata.json, falling back to session_context.json when it is missing.
func rovodevWorkspace(sessionDir string) string {
	for _, name := range []string{"metadata.json", "session_context.json"} {
		data, err := os.ReadFile(filepath.Join(sessionDir, name))
		if err != nil {
			continue
		}
		var raw struct {
			WorkspacePath string `json:"workspace_path"`
		}
		if err := json.Unmarshal(data, &raw); err == nil && raw.WorkspacePath != "" {
			return raw.WorkspacePath
		}
	}
	return ""
}

// rovodevPartText returns a part's text. Content is a string, or a list
// mixing strings and attachments when the user attached an image.
func rovodevPartText(raw json.RawMessage) string {
	var text string
	if err := json.Unmarshal(raw, &text); err == nil {
		return strings.TrimSpace(text)
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return ""
	}
	var texts []string
	for _, item := range items {
		var s string
		if err := json.Unmarshal(item, &s); err == nil && strings.TrimSpace(s) != "" {
			texts = append(texts, strings.TrimSpace(s))
		}
	}
	return strings.Join(texts, "\n")
}

// rovodevToolPaths returns the file paths a tool call names. Rovo Dev's
// open_files takes a list in file_paths; the other file tools use file_path.
// pydantic-ai stores the args either as an object or as that object encoded
// in a JSON string, and Rovo Dev sessions contain both.
func rovodevToolPaths(raw json.RawMessage) []string {
	var encoded string
	if err := json.Unmarshal(raw, &encoded); err == nil {
		raw = json.RawMessage(encoded)
	}
	var args map[string]any
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil
	}
	paths := extractToolPaths(args)
	if list, ok := args["file_paths"].([]any); ok {
		for _, v := range list {
			if p, ok := v.(string); ok && p != "" {
				paths = append(paths, p)
			}
		}
	}
	return paths
}

// rovoDevIterationCounter matches the "You have used N iterations." part
// Rovo Dev adds to the request that returns each round of tool results.
var rovoDevIterationCounter = regexp.MustCompile(`^You have used \d+ iterations?\.?$`)

// isRovoDevSyntheticUserText filters out the context Rovo Dev adds to a
// request as extra user-prompt parts. These are not user intent.
func isRovoDevSyntheticUserText(text string) bool {
	t := strings.TrimSpace(text)
	for _, tag := range []string{"<system-reminder", "<system_reminder", "<system_message"} {
		if strings.HasPrefix(t, tag) {
			return true
		}
	}
	return rovoDevIterationCounter.MatchString(t)
}
