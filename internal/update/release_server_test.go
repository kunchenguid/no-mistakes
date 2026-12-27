package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const channelsPath = "/releases/download/channels/channels.json"

// serveRelease serves the v1.2.3 darwin/arm64 release, whose binary contains
// "new-binary", and returns its manifest URL and the client for the updater.
func serveRelease(t *testing.T) (manifestURL string, client *http.Client) {
	t.Helper()
	archiveName := "no-mistakes-v1.2.3-darwin-arm64.tar.gz"
	archive := makeTarGz(t, map[string][]byte{"bin/no-mistakes": []byte("new-binary")})
	sum := sha256.Sum256(archive)
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case channelsPath:
			fmt.Fprintf(w, `{"schema_version":1,"stable":{"tag_name":"v1.2.3","assets":[{"name":%q,"browser_download_url":%q},{"name":"checksums.txt","browser_download_url":%q}]}}`,
				archiveName, server.URL+"/archive", server.URL+"/checksums")
		case "/archive":
			_, _ = w.Write(archive)
		case "/checksums":
			fmt.Fprintf(w, "%s  %s\n", hex.EncodeToString(sum[:]), archiveName)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return server.URL + channelsPath, updaterClient(t, server, channelsPath, "/archive", "/checksums")
}

// updaterClient returns the HTTP client an updater under test reaches server
// with. It fails the test on a request for anything but the allowed paths.
//
// The check belongs here and not in the server's handler: any program on the
// computer can request a port a test opens, as port watchers looking for local
// dev servers do, and the handler cannot tell who is asking.
func updaterClient(t testing.TB, server *httptest.Server, allowed ...string) *http.Client {
	next := server.Client().Transport
	return &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		path, onServer := strings.CutPrefix(req.URL.String(), server.URL)
		if !onServer || !slices.Contains(allowed, path) {
			t.Errorf("updater requested %s, want only %q on %s", req.URL, allowed, server.URL)
			return nil, fmt.Errorf("unexpected request for %s", req.URL)
		}
		return next.RoundTrip(req)
	})}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

type recordingTB struct {
	testing.TB
	errors []string
}

func (r *recordingTB) Errorf(format string, args ...any) {
	r.errors = append(r.errors, fmt.Sprintf(format, args...))
}

// The update tests failed at random with `unexpected path "/"` when another
// program on the computer requested a test server's root path.
func TestReleaseServerIgnoresRequestsFromOtherPrograms(t *testing.T) {
	allowInsecureDownloads = true
	t.Cleanup(func() { allowInsecureDownloads = false })
	manifestURL, client := serveRelease(t)
	execPath := filepath.Join(t.TempDir(), "no-mistakes")
	if err := os.WriteFile(execPath, []byte("old-binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	u := &updater{
		appName:        "no-mistakes",
		currentVersion: "v1.2.2",
		platform:       platformSpec{GOOS: "darwin", GOARCH: "arm64"},
		manifestURL:    manifestURL,
		httpClient:     client,
		executablePath: execPath,
		now:            time.Now,
	}

	resp, err := http.Get(strings.TrimSuffix(manifestURL, channelsPath) + "/")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("stray request status = %d, want 404", resp.StatusCode)
	}

	if err := u.run(context.Background()); err != nil {
		t.Fatalf("update after a stray request error = %v", err)
	}
	if content, _ := os.ReadFile(execPath); string(content) != "new-binary" {
		t.Fatalf("executable = %q, want the new binary", content)
	}
}

// The same root path requested by the updater itself is still a test failure.
func TestReleaseServerFailsTheTestOnAWrongUpdaterRequest(t *testing.T) {
	allowInsecureDownloads = true
	t.Cleanup(func() { allowInsecureDownloads = false })
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()

	for _, wrongURL := range []string{server.URL + "/", "http://release-host.invalid" + channelsPath} {
		recorder := &recordingTB{TB: t}
		u := &updater{manifestURL: wrongURL, httpClient: updaterClient(recorder, server, channelsPath)}
		if _, err := u.fetchLatestRelease(context.Background()); err == nil {
			t.Errorf("fetching %s succeeded, want an error", wrongURL)
		}
		if len(recorder.errors) != 1 || !strings.Contains(recorder.errors[0], "updater requested "+wrongURL) {
			t.Errorf("test failures for %s = %q, want one naming the request", wrongURL, recorder.errors)
		}
	}
}
