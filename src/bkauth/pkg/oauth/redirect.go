/*
 * TencentBlueKing is pleased to support the open source community by making
 * 蓝鲸智云 - Auth 服务 (BlueKing - Auth) available.
 * Copyright (C) 2017 THL A29 Limited, a Tencent company. All rights reserved.
 * Licensed under the MIT License (the "License"); you may not use this file except
 * in compliance with the License. You may obtain a copy of the License at
 *
 *     http://opensource.org/licenses/MIT
 *
 * Unless required by applicable law or agreed to in writing, software distributed under
 * the License is distributed on an "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND,
 * either express or implied. See the License for the specific language governing permissions and
 * limitations under the License.
 *
 * We undertake not to change the open source license (MIT license) applicable
 * to the current version of the project delivered to anyone in the future.
 */

package oauth

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/net/publicsuffix"

	"bkauth/pkg/util"
)

const (
	// MaxDCRRedirectURICount bounds how many redirect_uris one DCR request may register.
	MaxDCRRedirectURICount = 10
	// MaxDCRRedirectURILength bounds a single redirect_uri length in bytes.
	MaxDCRRedirectURILength = 512

	// RFC 1035 / RFC 1123 DNS hostname bounds.
	maxDNSNameLength  = 253
	maxDNSLabelLength = 63
	maxPortNumber     = 65535
)

var (
	// forbiddenSchemes are never valid OAuth redirect targets regardless of allowlist
	// config, as they enable script execution (RFC 9700 §4.11), local file access,
	// or non-HTTP abuse.
	forbiddenSchemes = []string{"file", "data", "javascript", "vbscript", "ftp"}
)

// customSchemeRule is a compiled custom-scheme allowlist entry in
// "scheme://authority[/path]" form.
//
// Matching has two modes determined by the configured path:
//   - prefix == true  (no path or trailing "/"): matches any path under path.
//   - prefix == false (non-empty path without trailing "/"): exact path match.
//
// path stores the percent-escaped form (url.URL.EscapedPath) so that encoded
// slashes (%2f) in a request URI cannot satisfy a "/" boundary.
type customSchemeRule struct {
	scheme string // lowercase scheme, e.g. "vscode"
	host   string // lowercase authority, e.g. "publisher.extension"
	path   string // exact escaped path, or directory prefix ending with "/"
	prefix bool   // true when configured with no path or a trailing "/"
}

// DCRRedirectURIPolicy governs which redirect_uris are accepted during
// Dynamic Client Registration (RFC 7591).
//
// Policy model:
//  1. Loopback URIs (http/https on 127.0.0.1, localhost, [::1]) are always
//     allowed for native/CLI clients per RFC 8252 Section 7.3.
//  2. Non-loopback plain HTTP is always rejected (authorization code over
//     cleartext).
//  3. Non-loopback HTTPS is allowed only if the hostname matches an exact or
//     "*.domain.tld" entry in the HTTPS host allowlist.
//  4. Custom schemes are allowed only if scheme, authority, and path match an
//     entry in the custom-scheme allowlist.
//
// A nil or zero-value policy accepts loopback URIs only (fail-closed default).
type DCRRedirectURIPolicy struct {
	exactHTTPSHosts       map[string]struct{}
	wildcardHTTPSSuffixes []string // dot-prefixed lowercase suffixes, e.g. ".example.com"
	customSchemeRules     []customSchemeRule
}

// IsLoopbackHost reports whether host is a loopback address (RFC 8252 Section 7.3).
func IsLoopbackHost(host string) bool {
	switch strings.ToLower(host) {
	case "127.0.0.1", "::1", "[::1]", "localhost":
		return true
	}
	return false
}

// BuildAuthorizationRedirectURL builds the success redirect with authorization code (RFC 6749 Section 4.1.2).
// state is included only when non-empty (RFC 6749 §4.1.2: "REQUIRED if the 'state' parameter
// was present in the client authorization request").
func BuildAuthorizationRedirectURL(redirectURI, state, code string) string {
	q := url.Values{"code": {code}}
	if state != "" {
		q.Set("state", state)
	}
	return util.URLSetQuery(redirectURI, q)
}

// BuildErrorRedirectURL builds the error redirect (RFC 6749 Section 4.1.2.1).
// state is included only when non-empty.
func BuildErrorRedirectURL(redirectURI, state, errorCode, errorDesc string) string {
	q := url.Values{
		"error":             {errorCode},
		"error_description": {errorDesc},
	}
	if state != "" {
		q.Set("state", state)
	}
	return util.URLSetQuery(redirectURI, q)
}

// MatchRedirectURI checks if requestURI matches the registered registeredURI.
// For loopback addresses the port is ignored per RFC 8252 Section 7.3.
func MatchRedirectURI(registeredURI, requestURI string) bool {
	if registeredURI == requestURI {
		return true
	}

	reg, err := url.Parse(registeredURI)
	if err != nil {
		return false
	}

	if !IsLoopbackHost(reg.Hostname()) {
		return false
	}

	req, err := url.Parse(requestURI)
	if err != nil {
		return false
	}

	// RFC 3986 §6.2.2.1 & RFC 9700 §4.1.3: for loopback URIs only the port may
	// vary; scheme (already lowercased by url.Parse) and host are
	// case-insensitive, while path, query, fragment, and userinfo must match.
	return reg.Scheme == req.Scheme &&
		strings.EqualFold(reg.Hostname(), req.Hostname()) &&
		reg.Path == req.Path &&
		reg.RawQuery == req.RawQuery &&
		reg.ForceQuery == req.ForceQuery &&
		reg.Fragment == req.Fragment &&
		strings.Contains(registeredURI, "#") == strings.Contains(requestURI, "#") &&
		reg.User.String() == req.User.String()
}

// MatchRegisteredRedirectURI checks if requestURI matches any of the registered URIs.
func MatchRegisteredRedirectURI(registeredURIs []string, requestURI string) bool {
	for _, uri := range registeredURIs {
		if MatchRedirectURI(uri, requestURI) {
			return true
		}
	}
	return false
}

// ValidateSaaSRedirectURI is for server-side callbacks, not native clients.
// In particular, a loopback port must never be substituted for a registered port.
func ValidateSaaSRedirectURI(raw string) error {
	if len(raw) > MaxDCRRedirectURILength {
		return errors.New("redirect_uri is too long")
	}
	u, scheme, err := parseBaseRedirectURI(raw)
	if err != nil {
		return err
	}
	if scheme != "https" || u.Hostname() == "" || strings.Contains(u.Hostname(), "*") {
		return errors.New("an absolute HTTPS callback with a specific host is required")
	}
	return validateHostPort(u.Host)
}

// NewDCRRedirectURIPolicy compiles the configured DCR redirect URI allowlists.
// Valid entries are compiled into the returned policy; invalid entries are
// dropped (fail-closed) and reported in the returned error slice so callers
// can log them at startup without aborting the entire service.
//
// allowedHTTPSHosts accepts exact hostnames ("www.cursor.com") and dot-bounded
// subdomain wildcards with at least two domain labels ("*.example.com").
//
// allowedCustomSchemes accepts custom-scheme URIs with an explicit authority
// ("cursor://anysphere.cursor-mcp/oauth/callback" for exact path match, or
// "vscode://publisher.extension/" / "vscode://publisher.extension" for
// path-prefix match under that authority). Custom-scheme redirect URIs must
// not carry query parameters.
func NewDCRRedirectURIPolicy(
	allowedHTTPSHosts []string,
	allowedCustomSchemes []string,
) (*DCRRedirectURIPolicy, []error) {
	policy := &DCRRedirectURIPolicy{
		exactHTTPSHosts: make(map[string]struct{}, len(allowedHTTPSHosts)),
	}
	var errs []error

	seenSuffix := make(map[string]struct{})
	for i, raw := range allowedHTTPSHosts {
		host, isWildcard, err := parseHTTPSHostRule(raw)
		if err != nil {
			errs = append(errs, fmt.Errorf("dcrAllowedRedirectHTTPSHosts[%d] %q: %w", i, raw, err))
			continue
		}
		if isWildcard {
			suffix := "." + host
			if _, dup := seenSuffix[suffix]; !dup {
				seenSuffix[suffix] = struct{}{}
				policy.wildcardHTTPSSuffixes = append(policy.wildcardHTTPSSuffixes, suffix)
			}
			continue
		}
		policy.exactHTTPSHosts[host] = struct{}{}
	}

	for i, raw := range allowedCustomSchemes {
		rule, err := parseCustomSchemeRule(raw)
		if err != nil {
			errs = append(errs, fmt.Errorf("dcrAllowedRedirectCustomSchemes[%d] %q: %w", i, raw, err))
			continue
		}
		policy.customSchemeRules = append(policy.customSchemeRules, rule)
	}

	return policy, errs
}

// parseHTTPSHostRule parses one HTTPS host allowlist entry into a normalized
// lowercase domain and whether it represents a "*.domain.tld" subdomain rule.
// Entries must be bare hostnames (no scheme, port, path, or surrounding space)
// so operator config cannot silently mis-scope an allowlist rule.
func parseHTTPSHostRule(raw string) (host string, isWildcard bool, err error) {
	if raw == "" || strings.TrimSpace(raw) != raw {
		return "", false, errors.New("must be non-empty without surrounding whitespace")
	}
	if strings.ContainsAny(raw, ":/?#@") {
		return "", false, errors.New("must be a bare hostname without scheme, port, or path")
	}

	lower := strings.ToLower(raw)
	if rest, ok := strings.CutPrefix(lower, "*."); ok {
		if err := validateDomainHost(rest, true); err != nil {
			return "", false, err
		}
		return rest, true, nil
	}

	if err := validateDomainHost(lower, false); err != nil {
		return "", false, err
	}
	return lower, false, nil
}

// validateDomainHost enforces DNS hostname syntax (RFC 1123 / RFC 3696) on an
// already-lowercased host. It is shared by config-time allowlist parsing and
// runtime request-host validation:
//   - Rejects IP literals (non-loopback IPs are never trusted via domain allowlists).
//   - Requires at least two labels when isWildcardBase is true so overly broad
//     rules like "*.com" are rejected at config load time.
//   - Validates every label against RFC 1123 to reject non-DNS characters
//     (e.g. "*", ";", whitespace) that Go's url.Parse permits in reg-name hosts.
func validateDomainHost(host string, isWildcardBase bool) error {
	if host == "" {
		return errors.New("host cannot be empty")
	}
	if len(host) > maxDNSNameLength {
		return errors.New("host exceeds maximum DNS length")
	}
	if strings.Contains(host, "*") {
		return errors.New("wildcard '*' is only allowed as a single leading '*.' prefix")
	}
	if strings.HasPrefix(host, ".") || strings.HasSuffix(host, ".") || strings.Contains(host, "..") {
		return errors.New("invalid dot placement in host")
	}
	if net.ParseIP(host) != nil {
		return errors.New("IP literals are not allowed in HTTPS host allowlist")
	}
	labels := strings.Split(host, ".")
	if isWildcardBase && len(labels) < 2 {
		return errors.New("wildcard suffix must contain at least two domain labels (e.g. '*.example.com')")
	}
	for _, label := range labels {
		if !isValidDNSLabel(label) {
			return fmt.Errorf("invalid DNS label %q in host", label)
		}
	}
	// RFC 3696 §2: the top-level domain label cannot be all-numeric, which also
	// catches partial IPv4 wildcards such as "*.0.2.10".
	tld := labels[len(labels)-1]
	if isAllDigits(tld) {
		return errors.New("top-level domain label must not be all-numeric")
	}
	// Reject wildcards directly over a public suffix (e.g. "*.co.uk", "*.com.cn",
	// "*.github.io") where any third party can register sibling subdomains.
	// Private/unlisted enterprise TLDs (e.g. "*.corp.internal") still derive an
	// eTLD+1 and remain allowed.
	if isWildcardBase {
		if _, err := publicsuffix.EffectiveTLDPlusOne(host); err != nil {
			return errors.New("wildcard suffix must not be a public suffix (e.g. '*.co.uk', '*.github.io')")
		}
	}
	return nil
}

// isValidDNSLabel checks an already-lowercased DNS label against RFC 1123 §2.1:
// 1..63 ASCII alphanumeric characters or '-', starting and ending with alphanumeric.
func isValidDNSLabel(label string) bool {
	if len(label) == 0 || len(label) > maxDNSLabelLength {
		return false
	}
	for i := 0; i < len(label); i++ {
		c := label[i]
		isAlnum := (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')
		if isAlnum {
			continue
		}
		if c == '-' && i > 0 && i < len(label)-1 {
			continue
		}
		return false
	}
	return true
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// parseBaseRedirectURI parses raw and enforces scheme-independent URI safety
// invariants shared by custom-scheme rule parsing and runtime DCR validation:
// non-empty, no whitespace, valid scheme, not a forbidden executable scheme,
// no fragment (including bare trailing "#"), no userinfo, and no "\" or ".."
// path traversal segments.
func parseBaseRedirectURI(raw string) (*url.URL, string, error) {
	if raw == "" {
		return nil, "", errors.New("cannot be empty")
	}
	// Go's url.Parse accepts unencoded spaces in paths (e.g. trailing space),
	// which violates RFC 3986 and causes subtle mismatch bugs.
	if strings.ContainsAny(raw, " \t\r\n") {
		return nil, "", errors.New("must not contain whitespace")
	}

	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme == "" {
		return nil, "", errors.New("is not a valid URL")
	}

	scheme := strings.ToLower(parsed.Scheme)
	if slices.Contains(forbiddenSchemes, scheme) {
		return nil, "", fmt.Errorf("scheme '%s' is not allowed", parsed.Scheme)
	}

	// RFC 6749 §3.1.2: redirect URI MUST NOT include a fragment component.
	// Check raw for "#" as well because url.Parse leaves Fragment empty on a
	// trailing bare "#" (e.g. "http://localhost/callback#").
	if parsed.Fragment != "" || strings.Contains(raw, "#") {
		return nil, "", errors.New("must not contain a fragment (#)")
	}
	// Reject userinfo to prevent authority confusion (e.g. "https://trusted.example.com@evil.test/cb").
	if parsed.User != nil {
		return nil, "", errors.New("must not contain userinfo")
	}
	// Check the percent-decoded Path so both literal and encoded forms ("\\",
	// "%5c", "..", "%2e%2e", "..%2f") are caught. Backslashes are rejected
	// because Windows and Electron protocol handlers often normalize "\" to "/".
	if strings.Contains(parsed.Path, "\\") {
		return nil, "", errors.New("path must not contain backslashes")
	}
	if hasDotDotSegment(parsed.Path) {
		return nil, "", errors.New("path must not contain '..' segments")
	}

	return parsed, scheme, nil
}

// parseCustomSchemeRule parses one custom-scheme allowlist entry.
//
// Only hierarchical "scheme://authority[/path]" URIs without query or fragment
// are accepted; opaque URIs (e.g. "urn:...") and authority-less URIs (e.g.
// "cursor:///...") are rejected because an explicit authority is needed to
// scope trust to one desktop app or extension handler. http, https, and
// forbiddenSchemes are rejected so custom-scheme rules cannot bypass the HTTPS
// host policy.
func parseCustomSchemeRule(raw string) (customSchemeRule, error) {
	if raw == "" || strings.TrimSpace(raw) != raw {
		return customSchemeRule{}, errors.New("must be non-empty without surrounding whitespace")
	}
	if !strings.Contains(raw, "://") {
		return customSchemeRule{}, errors.New("must use 'scheme://authority[/path]' form")
	}

	parsed, scheme, err := parseBaseRedirectURI(raw)
	if err != nil {
		return customSchemeRule{}, err
	}
	if parsed.RawQuery != "" || parsed.ForceQuery {
		return customSchemeRule{}, errors.New("must not contain query")
	}
	if scheme == "http" || scheme == "https" {
		return customSchemeRule{}, fmt.Errorf("scheme '%s' is not allowed as a custom scheme rule", scheme)
	}
	if parsed.Host == "" {
		return customSchemeRule{}, errors.New("must include an explicit authority (host)")
	}
	if err := validateHostPort(parsed.Host); err != nil {
		return customSchemeRule{}, fmt.Errorf("invalid authority (%w)", err)
	}

	// Store the escaped path so prefix/exact matching compares literal "/"
	// boundaries and does not treat "%2f" as a path separator.
	escapedPath := parsed.EscapedPath()
	prefix := escapedPath == "" || strings.HasSuffix(escapedPath, "/")
	return customSchemeRule{
		scheme: scheme,
		host:   strings.ToLower(parsed.Host),
		path:   escapedPath,
		prefix: prefix,
	}, nil
}

// hasDotDotSegment reports whether a decoded URL path contains a ".." segment.
// Passing url.URL.Path (rather than RawPath) ensures "%2e%2e" and "..%2f" are
// decoded before splitting on "/".
func hasDotDotSegment(p string) bool {
	return slices.Contains(strings.Split(p, "/"), "..")
}

// Validate checks a single DCR redirect_uri in two stages:
//  1. Scheme-independent format and safety invariants (length, no whitespace,
//     no forbidden schemes, no fragment, no userinfo, no path traversal).
//  2. Scheme-specific allowlist policy (loopback, HTTPS host allowlist, or
//     custom-scheme allowlist without query parameters).
func (p *DCRRedirectURIPolicy) Validate(raw string) error {
	// --- Stage 1: format and safety invariants ---
	if len(raw) > MaxDCRRedirectURILength {
		return fmt.Errorf("redirect_uri exceeds maximum length of %d characters", MaxDCRRedirectURILength)
	}
	parsed, scheme, err := parseBaseRedirectURI(raw)
	if err != nil {
		return fmt.Errorf("redirect_uri %w: %s", err, raw)
	}

	// --- Stage 2: scheme-specific allowlist policy ---
	switch scheme {
	case "http":
		// Plain HTTP is only permitted on loopback addresses (RFC 8252 §7.3).
		if parsed.Host == "" {
			return fmt.Errorf("redirect_uri with scheme http must have a host: %s", raw)
		}
		if err := validateHostPort(parsed.Host); err != nil {
			return fmt.Errorf("redirect_uri has invalid authority (%w): %s", err, raw)
		}
		if !IsLoopbackHost(parsed.Hostname()) {
			return fmt.Errorf("redirect_uri with http scheme is only allowed for loopback hosts: %s", raw)
		}
		return nil

	case "https":
		if parsed.Host == "" {
			return fmt.Errorf("redirect_uri with scheme https must have a host: %s", raw)
		}
		if err := validateHostPort(parsed.Host); err != nil {
			return fmt.Errorf("redirect_uri has invalid authority (%w): %s", err, raw)
		}
		host := strings.ToLower(parsed.Hostname())
		if IsLoopbackHost(host) {
			return nil
		}
		if p.isHTTPSHostAllowed(host) {
			return nil
		}
		return fmt.Errorf("redirect_uri host '%s' is not allowed for dynamic registration", host)

	default:
		// Custom schemes require an explicit authority, no query parameters
		// (prevents parameter injection into desktop protocol handlers), and an
		// allowlist match against EscapedPath so "%2f" cannot mimic "/".
		if parsed.Host == "" {
			return fmt.Errorf("redirect_uri with custom scheme '%s' must include an authority: %s", parsed.Scheme, raw)
		}
		if err := validateHostPort(parsed.Host); err != nil {
			return fmt.Errorf("redirect_uri has invalid authority (%w): %s", err, raw)
		}
		if parsed.RawQuery != "" || parsed.ForceQuery {
			return fmt.Errorf("redirect_uri with custom scheme '%s' must not contain a query: %s", parsed.Scheme, raw)
		}
		host := strings.ToLower(parsed.Host)
		if p.isCustomSchemeAllowed(scheme, host, parsed.EscapedPath()) {
			return nil
		}
		return fmt.Errorf(
			"redirect_uri custom scheme '%s://%s' is not allowed for dynamic registration",
			scheme, host,
		)
	}
}

// validateHostPort validates the authority host[:port] component.
//
// Go's url.Parse accepts bracketed non-IPv6 hosts (e.g. "[localhost]",
// "[127.0.0.1]", "[app.example.com]"), bare trailing colons ("127.0.0.1:"),
// and out-of-range numeric ports (":0", ":99999"). This check enforces:
//   - Bracketed hosts must contain a pure IPv6 literal without a zone ID,
//     optionally followed by ":<1..65535>".
//   - Unbracketed hosts must not contain brackets, and any ":<port>" suffix
//     must parse cleanly with a port in 1..65535.
func validateHostPort(rawHost string) error {
	if strings.HasPrefix(rawHost, "[") {
		end := strings.Index(rawHost, "]")
		if end < 0 {
			return errors.New("missing closing ']' in bracketed host")
		}
		inner := rawHost[1:end]
		addr, err := netip.ParseAddr(inner)
		if err != nil || !addr.Is6() || addr.Is4In6() || addr.Zone() != "" {
			return fmt.Errorf("bracketed host %q must be a valid IPv6 literal", inner)
		}
		rest := rawHost[end+1:]
		if rest == "" {
			return nil
		}
		if !strings.HasPrefix(rest, ":") {
			return fmt.Errorf("unexpected trailing characters after ']': %q", rest)
		}
		return validatePortString(rest[1:])
	}

	if strings.ContainsAny(rawHost, "[]") {
		return errors.New("unexpected bracket in host")
	}
	if !strings.Contains(rawHost, ":") {
		return nil
	}
	_, portStr, err := net.SplitHostPort(rawHost)
	if err != nil {
		return errors.New("malformed host:port")
	}
	return validatePortString(portStr)
}

func validatePortString(portStr string) error {
	if portStr == "" {
		return errors.New("port cannot be empty")
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > maxPortNumber {
		return fmt.Errorf("port %q must be between 1 and %d", portStr, maxPortNumber)
	}
	return nil
}

// isHTTPSHostAllowed checks an already-lowercased hostname against the exact
// and wildcard HTTPS allowlists.
//
// validateDomainHost runs first because Go's url.Parse accepts non-DNS
// characters and malformed dots (e.g. "*.example.com", "..example.com",
// "foo;bar.example.com") in Hostname(), which would otherwise satisfy a naive
// suffix check against ".example.com".
func (p *DCRRedirectURIPolicy) isHTTPSHostAllowed(host string) bool {
	if p == nil || validateDomainHost(host, false) != nil {
		return false
	}
	if _, ok := p.exactHTTPSHosts[host]; ok {
		return true
	}
	for _, suffix := range p.wildcardHTTPSSuffixes {
		// suffix begins with "." (e.g. ".example.com"); requiring len(host) > len(suffix)
		// ensures at least one subdomain label precedes it and bare "example.com" fails.
		if strings.HasSuffix(host, suffix) && len(host) > len(suffix) {
			return true
		}
	}
	return false
}

// isCustomSchemeAllowed checks whether (scheme, host, reqPath) matches any
// compiled custom-scheme rule. scheme and host must be lowercased, and reqPath
// must be the escaped path from url.URL.EscapedPath().
func (p *DCRRedirectURIPolicy) isCustomSchemeAllowed(scheme, host, reqPath string) bool {
	if p == nil {
		return false
	}
	for _, rule := range p.customSchemeRules {
		if rule.scheme != scheme || rule.host != host {
			continue
		}
		// Authority-wide rule ("app://host" or "app://host/"): allow empty or any rooted path.
		if rule.path == "" || rule.path == "/" {
			return reqPath == "" || strings.HasPrefix(reqPath, "/")
		}
		// Sub-directory prefix rule ("app://host/oauth/"): trailing "/" guarantees boundary safety.
		if rule.prefix {
			if strings.HasPrefix(reqPath, rule.path) {
				return true
			}
			continue
		}
		// Exact path rule ("app://host/oauth/callback").
		if reqPath == rule.path {
			return true
		}
	}
	return false
}
