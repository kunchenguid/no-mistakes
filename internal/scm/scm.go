package scm

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/shellenv"
	"github.com/kunchenguid/no-mistakes/internal/winproc"
	"gopkg.in/yaml.v3"
)

type Provider string

const (
	ProviderGitHub      Provider = "github"
	ProviderGitLab      Provider = "gitlab"
	ProviderBitbucket   Provider = "bitbucket"
	ProviderAzureDevOps Provider = "azuredevops"
	ProviderForgejo     Provider = "forgejo"
	ProviderGitea       Provider = "gitea"
	ProviderOrigin      Provider = "origin"
	ProviderUnknown     Provider = "unknown"
)

// pluginProviderPrefix namespaces operator-configured provider plugins
// (global provider_plugins). The prefix keeps a plugin identity from ever
// colliding with a built-in provider, so every built-in switch on Provider
// keeps falling through to its default branch for a plugin.
const pluginProviderPrefix = "plugin:"

// BuiltinProviders lists the provider names compiled into no-mistakes. Plugin
// names must not reuse them, so an operator reading "provider gitea" in a log
// never has to wonder which implementation ran.
var BuiltinProviders = []Provider{
	ProviderGitHub,
	ProviderGitLab,
	ProviderBitbucket,
	ProviderAzureDevOps,
	ProviderForgejo,
	ProviderGitea,
	ProviderOrigin,
	ProviderUnknown,
}

// PluginProvider returns the provider identity for the configured provider
// plugin name.
func PluginProvider(name string) Provider {
	return Provider(pluginProviderPrefix + name)
}

// PluginName reports the configured plugin name when p identifies a provider
// plugin.
func (p Provider) PluginName() (string, bool) {
	name, ok := strings.CutPrefix(string(p), pluginProviderPrefix)
	if !ok || name == "" {
		return "", false
	}
	return name, true
}

// IsPlugin reports whether p identifies an operator-configured provider plugin.
func (p Provider) IsPlugin() bool {
	_, ok := p.PluginName()
	return ok
}

// ClosesIssuesFromPRBody reports whether the built-in provider p closes issues
// from a closing keyword in the pull request body. It is what the provider's
// Host declares as Capabilities.ClosingReferences; no plugin can declare it.
func (p Provider) ClosesIssuesFromPRBody() bool {
	return p == ProviderGitHub || p == ProviderGitLab
}

type sshHostnameLookup func(context.Context, string) (string, error)

// DetectProvider identifies the SCM provider for url. SSH host aliases are
// resolved through the user's SSH configuration before detection falls back to
// ProviderUnknown.
func DetectProvider(remoteURL string) Provider {
	return DetectProviderContext(context.Background(), remoteURL)
}

// DetectProviderContext is DetectProvider with caller-controlled cancellation.
func DetectProviderContext(ctx context.Context, remoteURL string) Provider {
	return detectProvider(ctx, remoteURL, lookupSSHHostname)
}

// DetectProviderWithForgejoBaseURL detects a provider while allowing an
// explicit forgejo-axi base URL to identify an otherwise-unrecognizable
// self-hosted Forgejo origin. Known hosted providers keep precedence so a
// stray Forgejo setting cannot reroute GitHub, GitLab, Bitbucket, Azure,
// or Cursor Origin.
func DetectProviderWithForgejoBaseURL(remoteURL, forgejoBaseURL string) Provider {
	return DetectProviderContextWithForgejoBaseURL(context.Background(), remoteURL, forgejoBaseURL)
}

// ForgejoEnvironment carries the Forgejo settings provider detection may
// consult. SSHDomain mirrors Forgejo's own SSH_DOMAIN setting: the hostname an
// instance publishes in SSH clone URLs when it differs from the web host in
// BaseURL. Named fields keep two hostname-shaped strings from being swapped at
// a call site.
type ForgejoEnvironment struct {
	BaseURL   string
	SSHDomain string
}

// DetectProviderContextWithForgejo is DetectProviderContextWithForgejoBaseURL
// plus the declared SSH hostname, so a self-hosted Forgejo whose SSH_DOMAIN
// differs from its web host is recognized from an SSH remote. Hosted providers
// and glab-, gh-, and tea-configured hosts are consulted first; against the
// remaining hostname guesses the declared domain has exactly the standing a
// FORGEJO_BASE_URL match already has. An SSH domain is inert without a valid
// base URL.
func DetectProviderContextWithForgejo(ctx context.Context, remoteURL string, forgejo ForgejoEnvironment) Provider {
	return detectProviderWithForgejo(ctx, remoteURL, forgejo, lookupSSHHostname)
}

// DetectProviderStaticContext identifies providers from the remote URL and
// SSH HostName resolution without consulting ambient gh, glab, or forgejo
// configuration. It is used when a caller already selected an explicit
// provider profile.
func DetectProviderStaticContext(ctx context.Context, url string) Provider {
	if provider := detectStaticProvider(url); provider != ProviderUnknown {
		return provider
	}
	host := resolveHost(ctx, url, lookupSSHHostname)
	if host == "" || strings.EqualFold(host, ExtractHost(url)) {
		return ProviderUnknown
	}
	return detectStaticProvider(host)
}

// detectStaticProvider recognizes providers purely from URL/host text, with no
// ambient CLI configuration consulted.
func detectStaticProvider(url string) Provider {
	lower := strings.ToLower(url)
	if strings.Contains(lower, "codeberg.org") || strings.Contains(lower, "forgejo") {
		return ProviderForgejo
	}
	if detectCursorOrigin(url) {
		return ProviderOrigin
	}
	return detectLegacyProviderHost(lower)
}

// DetectProviderContextWithForgejoBaseURL is DetectProviderWithForgejoBaseURL
// with caller-controlled cancellation for SSH host alias resolution.
func DetectProviderContextWithForgejoBaseURL(ctx context.Context, remoteURL, forgejoBaseURL string) Provider {
	return detectProviderWithForgejoBaseURL(ctx, remoteURL, forgejoBaseURL, lookupSSHHostname)
}

func detectProvider(ctx context.Context, remoteURL string, lookup sshHostnameLookup) Provider {
	return detectProviderWithForgejo(ctx, remoteURL, ForgejoEnvironment{
		BaseURL:   os.Getenv("FORGEJO_BASE_URL"),
		SSHDomain: os.Getenv("FORGEJO_SSH_DOMAIN"),
	}, lookup)
}

func detectProviderWithForgejoBaseURL(ctx context.Context, remoteURL, forgejoBaseURL string, lookup sshHostnameLookup) Provider {
	return detectProviderWithForgejo(ctx, remoteURL, ForgejoEnvironment{BaseURL: forgejoBaseURL}, lookup)
}

func detectProviderWithForgejo(ctx context.Context, remoteURL string, forgejo ForgejoEnvironment, lookup sshHostnameLookup) Provider {
	originalHost := ExtractHost(remoteURL)
	host := resolveHost(ctx, remoteURL, lookup, forgejo.claimsAddress)
	if host == "" {
		return ProviderUnknown
	}
	if provider := detectHostedProvider(host); provider != ProviderUnknown {
		return provider
	}
	if detectCursorOriginWeb(remoteURL) {
		return ProviderOrigin
	}
	if glabKnowsHost(host) {
		return ProviderGitLab
	}
	if ghKnowsHost(host) {
		return ProviderGitHub
	}
	// Fallback for Gitea, which is nearly always self-hosted at an arbitrary
	// hostname with no distinguishing substring at all: consult the tea CLI's
	// own login config. If the remote's host is one tea is configured to talk
	// to, treat it as Gitea.
	if teaKnowsHost(host) {
		return ProviderGitea
	}
	if strings.EqualFold(host, originalHost) {
		if forgejoBaseMatchesRemote(forgejo.BaseURL, remoteURL) {
			return ProviderForgejo
		}
	} else if forgejoBaseMatchesResolvedRemote(forgejo.BaseURL, remoteURL, host) {
		return ProviderForgejo
	}
	// A declared SSH domain deliberately has the same standing as the base-URL
	// matches above: consulted after the hosted providers and the glab, gh, and
	// tea configs, and ahead of the substring host heuristic below.
	if forgejoSSHDomainMatchesRemote(forgejo, remoteURL, host) {
		return ProviderForgejo
	}
	if host == "codeberg.org" || strings.Contains(host, "forgejo") {
		return ProviderForgejo
	}
	return detectLegacyProviderHost(host)
}

func detectHostedProvider(host string) Provider {
	switch {
	case host == "github.com" || strings.HasSuffix(host, ".github.com"):
		return ProviderGitHub
	case host == "gitlab.com" || strings.HasSuffix(host, ".gitlab.com"):
		return ProviderGitLab
	case host == "bitbucket.org" || strings.HasSuffix(host, ".bitbucket.org"):
		return ProviderBitbucket
	case host == "dev.azure.com" || strings.HasSuffix(host, ".dev.azure.com") || strings.HasSuffix(host, ".visualstudio.com"):
		return ProviderAzureDevOps
	case isCursorOriginGitHost(host):
		return ProviderOrigin
	default:
		return ProviderUnknown
	}
}

func detectLegacyProviderHost(host string) Provider {
	switch {
	case strings.Contains(host, "github.com"):
		return ProviderGitHub
	case strings.Contains(host, "gitlab.com") || strings.Contains(host, "gitlab."):
		return ProviderGitLab
	case strings.Contains(host, "bitbucket.org"):
		return ProviderBitbucket
	case strings.Contains(host, "dev.azure.com") || strings.Contains(host, "visualstudio.com"):
		// Covers dev.azure.com, ssh.dev.azure.com, {org}.visualstudio.com, and
		// the legacy vs-ssh.visualstudio.com SSH host.
		return ProviderAzureDevOps
	default:
		return ProviderUnknown
	}
}

// isCursorOriginGitHost reports whether host is Cursor Origin's git forge.
// The web UI lives on cursor.com/codebase/...; that is detectCursorOriginWeb.
func isCursorOriginGitHost(host string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	return host == "origin.cursor.com" || strings.HasSuffix(host, ".origin.cursor.com")
}

// detectCursorOrigin reports whether remote is a Cursor Origin git URL or a
// cursor.com/codebase web PR URL. Bare cursor.com pages (docs, changelog)
// must not match.
func detectCursorOrigin(remote string) bool {
	if isCursorOriginGitHost(ExtractHost(remote)) {
		return true
	}
	return detectCursorOriginWeb(remote)
}

func detectCursorOriginWeb(remote string) bool {
	if ExtractHost(remote) != "cursor.com" {
		return false
	}
	path := strings.ToLower(RepoPath(remote))
	return strings.HasPrefix(path, "codebase/")
}

// ResolveHost returns the canonical host for a remote. For SSH remotes it
// honors HostName mappings from the user's SSH configuration while preserving
// the original remote URL for all Git operations. The SSH-over-HTTPS endpoints
// ssh.github.com and altssh.gitlab.com are returned as github.com and gitlab.com.
// An IP address HostName yields to the remote's own name when that name is a
// public hosted forge and no forge CLI is configured for the address.
func ResolveHost(ctx context.Context, remote string) string {
	return resolveHost(ctx, remote, lookupSSHHostname)
}

// ResolveHostKeeping is ResolveHost for a caller holding configuration this
// package cannot see: an address that claimed reports as configured is kept.
func ResolveHostKeeping(ctx context.Context, remote string, claimed func(address string) bool) string {
	return resolveHost(ctx, remote, lookupSSHHostname, claimed)
}

// ResolveForgejoHost is ResolveHost that also keeps an address the Forgejo
// settings name.
func ResolveForgejoHost(ctx context.Context, remote string, forgejo ForgejoEnvironment) string {
	return ResolveHostKeeping(ctx, remote, forgejo.claimsAddress)
}

// claimsAddress reports whether the Forgejo settings name address as the
// instance's web host or SSH domain.
func (f ForgejoEnvironment) claimsAddress(address string) bool {
	_, base, err := NormalizeForgejoBaseURL(f.BaseURL)
	if err != nil {
		return false
	}
	if canonicalSSHHost(base.Hostname()) == address {
		return true
	}
	domain, err := NormalizeForgejoSSHDomain(f.SSHDomain)
	return err == nil && ForgejoSSHDomainMatchesHost(address, domain)
}

func resolveHost(ctx context.Context, remote string, lookup sshHostnameLookup, claimed ...func(address string) bool) string {
	host := ExtractHost(remote)
	if host == "" || !isSSHRemote(remote) || lookup == nil {
		return host
	}

	resolved, err := lookup(ctx, host)
	if err != nil {
		return host
	}
	resolved = strings.ToLower(strings.TrimSpace(resolved))
	// A bare address must never reach stripPort, which reads the last group of
	// an IPv6 address as a port.
	if address := canonicalSSHHost(resolved); net.ParseIP(address) != nil {
		if name := canonicalProviderHost(host); isPublicForgeHost(name) && !forgeCLIKnowsHost(address) &&
			!slices.ContainsFunc(claimed, func(claims func(string) bool) bool { return claims(address) }) {
			return name
		}
	}
	if net.ParseIP(resolved) == nil {
		resolved = stripPort(resolved)
	}
	if resolved == "" {
		return host
	}
	return canonicalProviderHost(resolved)
}

// isPublicForgeHost reports whether host by itself names a public hosted forge,
// with no CLI configuration consulted.
func isPublicForgeHost(host string) bool {
	return detectHostedProvider(host) != ProviderUnknown || host == "codeberg.org"
}

// forgeCLIKnowsHost reports whether host is configured in glab, gh, or tea.
func forgeCLIKnowsHost(host string) bool {
	return glabKnowsHost(host) || ghKnowsHost(host) || teaKnowsHost(host)
}

// canonicalProviderHost maps the two provider SSH-over-HTTPS endpoints back
// to the host their API clients and credential stores use. Any other
// hostname, including GitHub Enterprise and self-hosted GitLab, is unchanged.
func canonicalProviderHost(host string) string {
	switch host {
	case "ssh.github.com":
		return "github.com"
	case "altssh.gitlab.com":
		return "gitlab.com"
	default:
		return host
	}
}

func isSSHRemote(remote string) bool {
	remote = strings.TrimSpace(remote)
	lower := strings.ToLower(remote)
	if strings.HasPrefix(lower, "ssh://") {
		return true
	}
	if strings.Contains(remote, "://") {
		return false
	}
	colon := strings.IndexByte(remote, ':')
	if colon <= 0 {
		return false
	}
	if colon == 1 && len(remote) >= 3 && ((remote[0] >= 'a' && remote[0] <= 'z') || (remote[0] >= 'A' && remote[0] <= 'Z')) && (remote[2] == '/' || remote[2] == '\\') {
		return false
	}
	slash := strings.IndexAny(remote, `/\\`)
	return slash < 0 || colon < slash
}

func lookupSSHHostname(ctx context.Context, alias string) (string, error) {
	lookupCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	cmd := exec.CommandContext(lookupCtx, "ssh", "-G", "--", alias)
	shellenv.ConfigureShellCommand(cmd)
	out, err := shellenv.OutputShellCommand(cmd)
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && strings.EqualFold(fields[0], "hostname") {
			return fields[1], nil
		}
	}
	return "", nil
}

func forgejoBaseMatchesRemote(baseRaw, remoteRaw string) bool {
	_, base, err := NormalizeForgejoBaseURL(baseRaw)
	if err != nil {
		return false
	}
	remoteHost, remotePath, remoteScheme, ok := providerRemoteParts(remoteRaw)
	if !ok {
		return false
	}
	if remoteScheme == "http" || remoteScheme == "https" {
		if normalizedHTTPAuthority(remoteScheme, remoteHost) != normalizedHTTPAuthority(base.Scheme, base.Host) {
			return false
		}
	} else if !strings.EqualFold(stripPort(remoteHost), base.Hostname()) {
		// SSH clone ports commonly differ from the Forgejo web port.
		return false
	}
	return forgejoPathsMatch(base.Path, remotePath)
}

func normalizedHTTPAuthority(scheme, authority string) string {
	parsed := &url.URL{Host: authority}
	hostname := strings.ToLower(parsed.Hostname())
	port := parsed.Port()
	if (strings.EqualFold(scheme, "http") && port == "80") || (strings.EqualFold(scheme, "https") && port == "443") {
		port = ""
	}
	if port != "" {
		return net.JoinHostPort(hostname, port)
	}
	if strings.Contains(hostname, ":") {
		return "[" + hostname + "]"
	}
	return hostname
}

func forgejoBaseMatchesResolvedRemote(baseRaw, remoteRaw, resolvedHost string) bool {
	_, base, err := NormalizeForgejoBaseURL(baseRaw)
	if err != nil {
		return false
	}
	if !SameHost(resolvedHost, base.Hostname()) {
		return false
	}
	_, remotePath, _, ok := providerRemoteParts(remoteRaw)
	return ok && forgejoPathsMatch(base.Path, remotePath)
}

// forgejoSSHDomainMatchesRemote reports whether remote is an SSH origin of the
// configured Forgejo instance reached through its declared SSH hostname.
// Forgejo's SSH_DOMAIN setting lets an instance publish clone URLs on a host
// that differs from its web base URL, which no comparison against that base URL
// can match. The base URL stays required and its path prefix must still match:
// the SSH domain only names the clone host of an already-configured instance,
// never a new one.
func forgejoSSHDomainMatchesRemote(forgejo ForgejoEnvironment, remoteRaw, resolvedHost string) bool {
	domain, err := NormalizeForgejoSSHDomain(forgejo.SSHDomain)
	if err != nil {
		return false
	}
	_, base, err := NormalizeForgejoBaseURL(forgejo.BaseURL)
	if err != nil {
		return false
	}
	if !ForgejoSSHDomainMatchesHost(resolvedHost, domain) {
		return false
	}
	_, remotePath, remoteScheme, ok := providerRemoteParts(remoteRaw)
	if !ok || remoteScheme != "ssh" {
		return false
	}
	return forgejoPathsMatch(base.Path, remotePath)
}

func forgejoPathsMatch(basePath, remotePath string) bool {
	prefix := providerPathParts(basePath)
	remote := providerPathParts(remotePath)
	if len(remote) == len(prefix)+4 && remote[len(remote)-2] == "pulls" {
		number, err := strconv.Atoi(remote[len(remote)-1])
		if err != nil || number <= 0 {
			return false
		}
		remote = remote[:len(remote)-2]
	}
	if len(remote) != len(prefix)+2 {
		return false
	}
	for i := range prefix {
		if remote[i] != prefix[i] {
			return false
		}
	}
	return true
}

func providerRemoteParts(raw string) (host, remotePath, scheme string, ok bool) {
	raw = strings.TrimSpace(raw)
	if strings.Contains(raw, "://") {
		parsed, err := url.Parse(raw)
		if err != nil || parsed.Host == "" || parsed.RawQuery != "" || parsed.Fragment != "" {
			return "", "", "", false
		}
		scheme = strings.ToLower(parsed.Scheme)
		if !ForgejoRemoteSchemeSupported(scheme) {
			return "", "", "", false
		}
		return parsed.Host, parsed.Path, scheme, true
	}
	colon := strings.Index(raw, ":")
	if colon <= 0 {
		return "", "", "", false
	}
	host = raw[:colon]
	if at := strings.LastIndex(host, "@"); at >= 0 {
		host = host[at+1:]
	}
	return host, raw[colon+1:], "ssh", host != ""
}

func providerPathParts(raw string) []string {
	raw = strings.Trim(strings.TrimSpace(raw), "/")
	raw = strings.TrimSuffix(raw, ".git")
	if raw == "" {
		return nil
	}
	return strings.Split(raw, "/")
}

func NormalizeForgejoBaseURL(raw string) (string, *url.URL, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", nil, fmt.Errorf("invalid Forgejo base URL %q", raw)
	}
	parsed.Scheme = strings.ToLower(parsed.Scheme)
	hostname := strings.ToLower(parsed.Hostname())
	if (parsed.Scheme != "http" && parsed.Scheme != "https") || hostname == "" {
		return "", nil, fmt.Errorf("invalid Forgejo base URL %q", raw)
	}
	if parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", nil, errors.New("Forgejo base URL must not contain credentials, a query, or a fragment")
	}
	port := parsed.Port()
	if (parsed.Scheme == "http" && port == "80") || (parsed.Scheme == "https" && port == "443") {
		port = ""
	}
	if port != "" {
		parsed.Host = net.JoinHostPort(hostname, port)
	} else if strings.Contains(hostname, ":") {
		parsed.Host = "[" + hostname + "]"
	} else {
		parsed.Host = hostname
	}
	parsed.Path = strings.TrimRight(path.Clean("/"+strings.Trim(parsed.Path, "/")), "/")
	if parsed.Path == "." || parsed.Path == "/" {
		parsed.Path = ""
	}
	parsed.RawPath = ""
	return strings.TrimRight(parsed.String(), "/"), parsed, nil
}

// errInvalidForgejoSSHDomain carries no part of the rejected value on purpose.
// This error reaches a step's skip reason, the step log, and the run database,
// and an operator can paste a clone URL with an embedded credential into the
// setting, so the text stays static the way NormalizeForgejoBaseURL keeps its
// credentials rejection value-free.
var errInvalidForgejoSSHDomain = errors.New("invalid Forgejo SSH domain; expected a bare hostname or IP address, with an optional port")

// NormalizeForgejoSSHDomain canonicalizes a declared Forgejo SSH domain to a
// lowercase bare host. Only an ASCII DNS hostname or an IP address is accepted,
// because nothing else can equal a remote's resolved host. A port is accepted
// and dropped, since an instance's SSH clone port varies independently of its
// hostname. A value carrying a scheme, path, credentials, query, or fragment is
// rejected rather than trimmed into something host-shaped, so a malformed
// setting fails closed exactly as an invalid base URL does. The error names
// nothing from the value; see errInvalidForgejoSSHDomain.
func NormalizeForgejoSSHDomain(raw string) (string, error) {
	value := strings.TrimSpace(raw)
	// The character filter rejects every shape a bare hostname cannot have: a
	// scheme or path (/), credentials (@), a query (?), and a fragment (#).
	if value == "" || strings.ContainsAny(value, "/@?#\\") {
		return "", errInvalidForgejoSSHDomain
	}
	// Parsing through a synthetic authority leaves host and port syntax,
	// including a bracketed IPv6 literal, to net/url instead of hand-rolled
	// splitting.
	parsed, err := url.Parse("ssh://" + value)
	if err != nil {
		return "", errInvalidForgejoSSHDomain
	}
	hostname := strings.ToLower(parsed.Hostname())
	if !matchableSSHDomainHost(hostname) {
		return "", errInvalidForgejoSSHDomain
	}
	if ip := net.ParseIP(hostname); ip != nil {
		// One spelling per address, so two ways of writing the same IPv6 address
		// still compare equal.
		return ip.String(), nil
	}
	return hostname, nil
}

// ForgejoSSHDomainMatchesHost reports whether a remote's resolved host is the
// host that an already-normalized Forgejo SSH domain names. The resolved host
// goes through the domain normalizer too, so an IPv6 remote host, which keeps
// its brackets through host extraction, matches the same address declared as the
// domain. That keeps the settings NormalizeForgejoSSHDomain accepts identical to
// the settings that can match a remote.
func ForgejoSSHDomainMatchesHost(resolvedHost, normalizedDomain string) bool {
	if normalizedDomain == "" {
		return false
	}
	return canonicalSSHHost(resolvedHost) == canonicalSSHHost(normalizedDomain)
}

// canonicalSSHHost reduces a host to the spelling NormalizeForgejoSSHDomain
// produces. A remote's resolved host reaches this code in three shapes: a name,
// a bare IP address from a URL's Hostname, and a bracketed IPv6 address from
// host extraction. Brackets come off first and an address is only then stripped
// of a port, because stripPort would otherwise read the last group of an
// unbracketed IPv6 address as one.
func canonicalSSHHost(host string) string {
	host = strings.ToLower(strings.TrimSpace(host))
	if inner, bracketed := strings.CutPrefix(host, "["); bracketed {
		if end := strings.Index(inner, "]"); end >= 0 {
			inner = inner[:end]
		}
		host = inner
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.String()
	}
	stripped := stripPort(host)
	if ip := net.ParseIP(stripped); ip != nil {
		return ip.String()
	}
	return stripped
}

// SameHost reports whether two hosts without ports are the same name or the
// same IP address, however an IPv6 address is spelled or bracketed.
func SameHost(a, b string) bool {
	a, b = strings.TrimSpace(a), strings.TrimSpace(b)
	if strings.EqualFold(a, b) {
		return true
	}
	ip := net.ParseIP(strings.Trim(a, "[]"))
	return ip != nil && ip.Equal(net.ParseIP(strings.Trim(b, "[]")))
}

// NamesHost reports whether a configured URL, or host with an optional port,
// names host.
func NamesHost(configured, host string) bool {
	if _, rest, isURL := strings.Cut(configured, "://"); isURL {
		configured = rest
	}
	configured, _, _ = strings.Cut(configured, "/")
	named := canonicalSSHHost(configured[strings.LastIndex(configured, "@")+1:])
	return named != "" && named == canonicalSSHHost(host)
}

// matchableSSHDomainHost reports whether host is an IP address or an ASCII DNS
// hostname, the only two shapes a resolved remote host can ever equal. A
// wildcard, a trailing dot, an empty label, a label edged by a hyphen or an
// underscore, a non-ASCII name, and the ":" that an unbracketed IPv6 literal
// collapses to are all rejected, so a setting that could never match fails
// loudly at the source instead of being stored and quietly ignored.
func matchableSSHDomainHost(host string) bool {
	if host == "" || len(host) > 253 {
		return false
	}
	if net.ParseIP(host) != nil {
		return true
	}
	for _, label := range strings.Split(host, ".") {
		if label == "" || len(label) > 63 {
			return false
		}
		// A hyphen and an underscore may join characters inside a label but
		// never begin or end one. Underscores earn their place because internal
		// DNS and an ssh -G HostName directive both hand back such names
		// verbatim, and the value has to compare equal to one of those.
		if isLabelJoiner(label[0]) || isLabelJoiner(label[len(label)-1]) {
			return false
		}
		for i := 0; i < len(label); i++ {
			char := label[i]
			if (char < 'a' || char > 'z') && (char < '0' || char > '9') && !isLabelJoiner(char) {
				return false
			}
		}
	}
	return true
}

func isLabelJoiner(char byte) bool { return char == '-' || char == '_' }

func ForgejoRemoteSchemeSupported(scheme string) bool {
	switch strings.ToLower(scheme) {
	case "http", "https", "ssh":
		return true
	default:
		return false
	}
}

// glabKnowsHost reports whether host appears in glab's configured hosts map,
// either as a top-level key or as a host's api_host. Any read/parse error is
// treated as "not configured" so detection fails closed to ProviderUnknown.
func glabKnowsHost(host string) bool {
	path := glabConfigPath()
	if path == "" {
		return false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	var cfg struct {
		Hosts map[string]struct {
			APIHost string `yaml:"api_host"`
		} `yaml:"hosts"`
	}
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return false
	}
	for key, h := range cfg.Hosts {
		if SameHost(key, host) || NamesHost(h.APIHost, host) {
			return true
		}
	}
	return false
}

// glabConfigPath resolves glab's config file location, preferring
// $GLAB_CONFIG_DIR, then $XDG_CONFIG_HOME/glab-cli, then ~/.config/glab-cli.
// It returns "" when no home/config directory can be determined.
func glabConfigPath() string {
	if dir := os.Getenv("GLAB_CONFIG_DIR"); dir != "" {
		return filepath.Join(dir, "config.yml")
	}
	if dir := os.Getenv("XDG_CONFIG_HOME"); dir != "" {
		return filepath.Join(dir, "glab-cli", "config.yml")
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".config", "glab-cli", "config.yml")
}

// ghKnowsHost reports whether host appears as a top-level key in gh's
// hosts.yml. Any read/parse error is treated as "not configured" so detection
// fails closed to ProviderUnknown.
func ghKnowsHost(host string) bool {
	path := ghConfigPath()
	if path == "" {
		return false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	var hosts map[string]interface{}
	if err := yaml.Unmarshal(data, &hosts); err != nil {
		return false
	}
	for key := range hosts {
		if SameHost(key, host) {
			return true
		}
	}
	return false
}

// ghConfigPath resolves gh's hosts config file location, preferring
// $GH_CONFIG_DIR, then $XDG_CONFIG_HOME/gh, then ~/.config/gh.
// It returns "" when no home/config directory can be determined.
func ghConfigPath() string {
	if dir := os.Getenv("GH_CONFIG_DIR"); dir != "" {
		return filepath.Join(dir, "hosts.yml")
	}
	if dir := os.Getenv("XDG_CONFIG_HOME"); dir != "" {
		return filepath.Join(dir, "gh", "hosts.yml")
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".config", "gh", "hosts.yml")
}

// teaKnowsHost reports whether host appears in either tea generation's config:
// as a login's url (or ssh_host) in tea 0.x's config.yml, or as an instance
// (or its ssh_host) in tea 1.0's hosts.yml. Any read/parse error is treated as
// "not configured" so detection fails closed to ProviderUnknown.
func teaKnowsHost(host string) bool {
	account := ResolveTeaAccount(host)
	return account.Login != "" || account.Instance != ""
}

// TeaAccount names the tea account configured for a host, in each tea
// generation's own terms. Unlike gh/glab, tea infers "which instance" from the
// working directory's git remote, which the daemon's detached bare-gate repo
// does not have, so every tea invocation must select the account explicitly.
// tea 0.x keeps named logins in config.yml and selects one with --login
// <name>; tea 1.0 (gitea/tea#1126) keeps instances in hosts.yml keyed by
// their normalized URL and selects one with --host <url>. Which field applies
// depends on the installed binary, which only the gitea Host probes, so both
// are resolved here.
type TeaAccount struct {
	Login    string // tea 0.x: logins[].name in config.yml
	Instance string // tea 1.0: a hosts.yml key, e.g. https://gitea.example.com
}

// ResolveTeaAccount returns the tea account configured for host; a field is
// "" when that generation's config has no match.
func ResolveTeaAccount(host string) TeaAccount {
	login, _ := teaLoginForHost(host)
	return TeaAccount{Login: login, Instance: teaInstanceForHost(host)}
}

// teaInstanceForHost returns the tea 1.0 hosts.yml instance whose URL host or
// ssh_host is host. Two instances on one hostname (different ports or base
// paths) are ambiguous and resolve to "", failing closed rather than letting
// map order pick one.
func teaInstanceForHost(host string) string {
	path := teaHostsPath()
	if path == "" {
		return ""
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var cfg struct {
		Hosts map[string]struct {
			SSHHost string `yaml:"ssh_host"`
		} `yaml:"hosts"`
	}
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return ""
	}
	match := ""
	for instance, entry := range cfg.Hosts {
		if !NamesHost(instance, host) && !NamesHost(entry.SSHHost, host) {
			continue
		}
		if match != "" {
			return ""
		}
		match = instance
	}
	return match
}

func teaLoginForHost(host string) (string, bool) {
	path := teaConfigPath()
	if path == "" {
		return "", false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	var cfg struct {
		Logins []struct {
			Name    string `yaml:"name"`
			URL     string `yaml:"url"`
			SSHHost string `yaml:"ssh_host"`
		} `yaml:"logins"`
	}
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return "", false
	}
	for _, login := range cfg.Logins {
		if NamesHost(login.URL, host) || NamesHost(login.SSHHost, host) {
			return login.Name, true
		}
	}
	return "", false
}

// teaConfigPath resolves tea 0.x's config.yml. tea 0.x has no CLI-specific
// override env var (unlike glab's GLAB_CONFIG_DIR or gh's GH_CONFIG_DIR); it
// persists to tea under its XDG config home (see teaDefaultConfigDirs). It
// returns "" when no home/config directory can be determined.
func teaConfigPath() string {
	return teaConfigFile("", "config.yml")
}

// teaHostsPath resolves tea 1.0's hosts.yml, which honors TEA_CONFIG_DIR
// before the same default directory tea 0.x uses.
func teaHostsPath() string {
	return teaConfigFile(os.Getenv("TEA_CONFIG_DIR"), "hosts.yml")
}

// teaConfigFile returns name inside dir when dir is set; otherwise the first
// of teaDefaultConfigDirs that holds name, else name in the first of them.
func teaConfigFile(dir, name string) string {
	if dir != "" {
		return filepath.Join(dir, name)
	}
	dirs := teaDefaultConfigDirs()
	if len(dirs) == 0 {
		return ""
	}
	for _, d := range dirs {
		path := filepath.Join(d, name)
		if _, err := os.Stat(path); err == nil {
			return path
		}
	}
	return filepath.Join(dirs[0], name)
}

// teaGOOS is runtime.GOOS, a variable so tests can exercise the macOS lookup
// on any platform.
var teaGOOS = runtime.GOOS

// teaDefaultConfigDirs lists where tea keeps its config, most preferred first.
// Both tea generations put it under adrg/xdg's config home: $XDG_CONFIG_HOME
// when set, else ~/Library/Application Support on macOS and ~/.config on
// Linux. Other platforms read only ~/.config/tea, as before. macOS falls back
// to ~/.config/tea, the only place this lookup used to read, so a setup that
// copied or linked tea's config there keeps working.
func teaDefaultConfigDirs() []string {
	if dir := os.Getenv("XDG_CONFIG_HOME"); dir != "" {
		return []string{filepath.Join(dir, "tea")}
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return nil
	}
	dotConfig := filepath.Join(home, ".config", "tea")
	if teaGOOS == "darwin" {
		return []string{filepath.Join(home, "Library", "Application Support", "tea"), dotConfig}
	}
	return []string{dotConfig}
}

func (p Provider) CLIName() string {
	switch p {
	case ProviderGitHub:
		return "gh"
	case ProviderGitLab:
		return "glab"
	case ProviderBitbucket:
		return "bb"
	case ProviderAzureDevOps:
		return "az"
	case ProviderForgejo:
		return "forgejo-axi"
	case ProviderGitea:
		return "tea"
	case ProviderOrigin:
		return "origin"
	default:
		return ""
	}
}

func (p Provider) AuthCheckCommand() []string {
	switch p {
	case ProviderGitHub:
		return []string{"gh", "auth", "status"}
	case ProviderGitLab:
		return []string{"glab", "auth", "status"}
	case ProviderBitbucket:
		return []string{"bb", "profile", "which"}
	case ProviderAzureDevOps:
		return []string{"az", "account", "show"}
	case ProviderForgejo:
		return []string{"forgejo-axi", "status", "--json"}
	case ProviderGitea:
		// `tea whoami` is gone in tea 1.0; an authenticated GET /user works
		// in both generations.
		return []string{"tea", "api", "/user"}
	case ProviderOrigin:
		return []string{"origin", "auth", "status"}
	default:
		return nil
	}
}

func CLIAvailable(provider Provider) bool {
	name := provider.CLIName()
	if name == "" {
		return false
	}
	_, err := exec.LookPath(name)
	return err == nil
}

func AuthConfigured(ctx context.Context, provider Provider, workDir string) bool {
	args := provider.AuthCheckCommand()
	if len(args) == 0 {
		return false
	}
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Dir = workDir
	winproc.Harden(cmd)
	return cmd.Run() == nil
}
