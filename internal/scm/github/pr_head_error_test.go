package github

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"
)

const prHeadCommand = "gh pr view 123 --repo test/repo --json headRefOid --jq .headRefOid"

func prHeadError(t *testing.T, stdout, stderr string) error {
	t.Helper()
	host := New(githubTestCmdFactory(map[string]githubTestResponse{
		prHeadCommand: {stdout: stdout, stderr: stderr, code: 1},
	}), nil, "", "test/repo")
	_, err := host.getPRHeadSHA(context.Background(), "123")
	if err == nil {
		t.Fatal("getPRHeadSHA() error = nil, want failure")
	}
	return err
}

func TestGetPRHeadSHAErrorCarriesStderr(t *testing.T) {
	err := prHeadError(t, "", "HTTP 401: Bad credentials\n")
	want := "gh pr view head commit: exit status 1: HTTP 401: Bad credentials"
	if err.Error() != want {
		t.Fatalf("error = %q, want %q", err, want)
	}
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		t.Fatalf("error %v no longer unwraps to the process error", err)
	}
}

func TestGetPRHeadSHAErrorRedactsTokens(t *testing.T) {
	const token = "ghp_FAKEFAKEFAKEFAKEFAKEFAKE1234"
	err := prHeadError(t, "", "bad token "+token+" rejected\n")
	if strings.Contains(err.Error(), token) || !strings.Contains(err.Error(), "[REDACTED]") {
		t.Fatalf("error = %q, want the token redacted", err)
	}
}

func TestGetPRHeadSHAErrorRedactsBeforeBounding(t *testing.T) {
	const token = "ghp_FAKEFAKEFAKEFAKEFAKEFAKE1234"
	stderr := strings.Repeat("x", maxErrorDetailBytes-10) + " " + token
	err := prHeadError(t, "", stderr)
	if strings.Contains(err.Error(), "ghp_") {
		t.Fatalf("error = %q, want no token fragment", err)
	}
}

func TestGetPRHeadSHAErrorBoundsMultiByteDetail(t *testing.T) {
	stderr := strings.Repeat("é", maxErrorDetailBytes)
	err := prHeadError(t, "", stderr)
	detail := strings.TrimPrefix(err.Error(), "gh pr view head commit: exit status 1: ")
	if !strings.HasSuffix(detail, "…(truncated)") {
		t.Fatalf("detail = %q, want truncation marker", detail)
	}
	body := strings.TrimSuffix(detail, "…(truncated)")
	if len(body) > maxErrorDetailBytes || strings.ContainsRune(body, '�') || strings.Trim(body, "é") != "" {
		t.Fatalf("body has %d bytes, want whole characters within %d", len(body), maxErrorDetailBytes)
	}
}

func TestGetPRHeadSHAErrorIsOneLine(t *testing.T) {
	err := prHeadError(t, "", "first\nsecond\n")
	if strings.Contains(err.Error(), "\n") {
		t.Fatalf("error = %q, want one line", err)
	}
}

func TestGetPRHeadSHAErrorWithoutStderrAddsNoDetail(t *testing.T) {
	err := prHeadError(t, "", "")
	if want := "gh pr view head commit: exit status 1"; err.Error() != want {
		t.Fatalf("error = %q, want %q", err, want)
	}
}

func TestGetPRHeadSHAErrorIgnoresStdoutWhenStderrIsEmpty(t *testing.T) {
	err := prHeadError(t, "stdout noise\n", "")
	if want := "gh pr view head commit: exit status 1"; err.Error() != want {
		t.Fatalf("error = %q, want %q", err, want)
	}
}
