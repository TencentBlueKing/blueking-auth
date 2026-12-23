/*
 * TencentBlueKing is pleased to support the open source community by making
 * 蓝鲸智云 - Auth服务(BlueKing - Auth) available.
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

package oauth_test

import (
	"strings"

	. "github.com/onsi/ginkgo/v2"
	"github.com/stretchr/testify/assert"

	"bkauth/pkg/oauth"
)

var _ = Describe("Redirect", func() {
	Describe("IsLoopbackHost", func() {
		DescribeTable("cases",
			func(host string, want bool) {
				assert.Equal(GinkgoT(), want, oauth.IsLoopbackHost(host))
			},
			Entry("127.0.0.1", "127.0.0.1", true),
			Entry("localhost", "localhost", true),
			Entry("uppercase LOCALHOST", "LOCALHOST", true),
			Entry("IPv6 ::1", "::1", true),
			Entry("[::1]", "[::1]", true),
			Entry("trailing dot localhost.", "localhost.", false),
			Entry("lookalike localhost.evil.com", "localhost.evil.com", false),
			Entry("example.com", "example.com", false),
			Entry("192.168.1.1", "192.168.1.1", false),
			Entry("127.0.0.2", "127.0.0.2", false),
			Entry("0.0.0.0", "0.0.0.0", false),
			Entry("empty", "", false),
		)
	})

	Describe("NewDCRRedirectURIPolicy", func() {
		It("accepts valid exact, wildcard, and private enterprise TLD entries", func() {
			p, errs := oauth.NewDCRRedirectURIPolicy(
				[]string{"www.cursor.com", "*.example.com", "*.dev.example.com", "*.corp.internal"},
				[]string{
					"cursor://anysphere.cursor-mcp/oauth/callback",
					"vscode://publisher.extension/",
					"myapp://oauth:8080/cb",
				},
			)
			assert.Empty(GinkgoT(), errs)
			assert.NoError(GinkgoT(), p.Validate("https://app.corp.internal/cb"))
			assert.NoError(GinkgoT(), p.Validate("myapp://oauth:8080/cb"))
		})

		DescribeTable("invalid allowedHTTPSHosts entries",
			func(hosts []string) {
				_, errs := oauth.NewDCRRedirectURIPolicy(hosts, nil)
				assert.NotEmpty(GinkgoT(), errs)
			},
			Entry("empty entry", []string{""}),
			Entry("whitespace padded", []string{" example.com "}),
			Entry("internal whitespace", []string{"foo bar.example.com"}),
			Entry("contains scheme", []string{"https://example.com"}),
			Entry("contains port", []string{"example.com:8443"}),
			Entry("contains path", []string{"example.com/callback"}),
			Entry("bare wildcard", []string{"*"}),
			Entry("single-label wildcard TLD", []string{"*.com"}),
			Entry("multi-label ICANN public suffix co.uk", []string{"*.co.uk"}),
			Entry("multi-label ICANN public suffix com.cn", []string{"*.com.cn"}),
			Entry("managed public suffix github.io", []string{"*.github.io"}),
			Entry("managed public suffix vercel.app", []string{"*.vercel.app"}),
			Entry("double wildcard", []string{"*.*.example.com"}),
			Entry("embedded wildcard", []string{"a.*.example.com"}),
			Entry("leading dot without asterisk", []string{".example.com"}),
			Entry("trailing dot", []string{"example.com."}),
			Entry("consecutive dots", []string{"a..example.com"}),
			Entry("leading hyphen in label", []string{"-bad.example.com"}),
			Entry("trailing hyphen in label", []string{"bad-.example.com"}),
			Entry("invalid DNS character", []string{"bad_host.example.com"}),
			Entry("label exceeding 63 chars", []string{strings.Repeat("a", 64) + ".example.com"}),
			Entry("IP literal", []string{"192.0.2.10"}),
			Entry("wildcard IP literal", []string{"*.0.2.10"}),
		)

		DescribeTable("invalid allowedCustomSchemes entries",
			func(schemes []string) {
				_, errs := oauth.NewDCRRedirectURIPolicy(nil, schemes)
				assert.NotEmpty(GinkgoT(), errs)
			},
			Entry("empty entry", []string{""}),
			Entry("whitespace padded", []string{" cursor://anysphere.cursor-mcp/ "}),
			Entry("internal whitespace", []string{"vscode://publisher.extension/a b"}),
			Entry("opaque urn without ://", []string{"urn:ietf:wg:oauth:2.0:oob"}),
			Entry("http scheme", []string{"http://example.com/cb"}),
			Entry("https scheme", []string{"https://example.com/cb"}),
			Entry("forbidden javascript scheme", []string{"javascript://alert(1)"}),
			Entry("forbidden vbscript scheme", []string{"vbscript://msgbox(1)"}),
			Entry("missing authority", []string{"cursor:///oauth/callback"}),
			Entry("empty trailing port in authority", []string{"myapp://oauth:/cb"}),
			Entry("port zero in authority", []string{"myapp://oauth:0/cb"}),
			Entry("port above 65535 in authority", []string{"myapp://oauth:65536/cb"}),
			Entry("non-IPv6 bracketed authority", []string{"myapp://[oauth]/cb"}),
			Entry("contains userinfo", []string{"cursor://user@anysphere.cursor-mcp/oauth/callback"}),
			Entry("contains query", []string{"cursor://anysphere.cursor-mcp/oauth/callback?a=1"}),
			Entry("contains bare query mark", []string{"cursor://anysphere.cursor-mcp/oauth/callback?"}),
			Entry("contains fragment", []string{"cursor://anysphere.cursor-mcp/oauth/callback#frag"}),
			Entry("contains bare fragment", []string{"cursor://anysphere.cursor-mcp/oauth/callback#"}),
			Entry("contains backslash", []string{"vscode://publisher.extension/a\\b"}),
			Entry("contains dot-dot segment", []string{"cursor://anysphere.cursor-mcp/../callback"}),
		)

		It("reports invalid entries while keeping valid ones (fail-closed)", func() {
			p, errs := oauth.NewDCRRedirectURIPolicy(
				[]string{"*.com", "www.cursor.com"},
				[]string{"javascript://alert(1)", "cursor://anysphere.cursor-mcp/"},
			)
			assert.Len(GinkgoT(), errs, 2)
			assert.NoError(GinkgoT(), p.Validate("https://www.cursor.com/agents/mcp/oauth/callback"))
			assert.NoError(GinkgoT(), p.Validate("cursor://anysphere.cursor-mcp/oauth/callback"))
			assert.Error(GinkgoT(), p.Validate("https://evil.test/callback"))
			assert.Error(GinkgoT(), p.Validate("javascript://alert(1)"))
		})
	})

	Describe("DCRRedirectURIPolicy.Validate", func() {
		It("nil policy accepts loopback only (safe default)", func() {
			var p *oauth.DCRRedirectURIPolicy
			assert.NoError(GinkgoT(), p.Validate("http://127.0.0.1:8080/callback"))
			assert.NoError(GinkgoT(), p.Validate("http://localhost/callback"))
			assert.NoError(GinkgoT(), p.Validate("http://LOCALHOST:3118/callback"))
			assert.NoError(GinkgoT(), p.Validate("http://[::1]:8080/callback"))
			assert.NoError(GinkgoT(), p.Validate("https://localhost:8443/callback"))
			assert.NoError(GinkgoT(), p.Validate("https://127.0.0.1:8443/callback"))
			assert.NoError(GinkgoT(), p.Validate("https://[::1]:8443/callback"))

			assert.Error(GinkgoT(), p.Validate("http://[localhost]/callback"))
			assert.Error(GinkgoT(), p.Validate("http://[127.0.0.1]:8080/callback"))
			assert.Error(GinkgoT(), p.Validate("https://example.com/callback"))
			assert.Error(GinkgoT(), p.Validate("http://example.com/callback"))
			assert.Error(GinkgoT(), p.Validate("cursor://anysphere.cursor-mcp/oauth/callback"))
		})

		Context("with configured allowlists", func() {
			var policy *oauth.DCRRedirectURIPolicy

			BeforeEach(func() {
				var errs []error
				policy, errs = oauth.NewDCRRedirectURIPolicy(
					[]string{
						"*.example.com",
						"antigravity.google",
						"www.cursor.com",
						"vscode.dev",
					},
					[]string{
						"cursor://anysphere.cursor-mcp/oauth/callback",
						"vscode://publisher.extension/",
						"vscode://scoped.extension/oauth/",
						"myapp://oauth",
					},
				)
				assert.Empty(GinkgoT(), errs)
			})

			DescribeTable("cases",
				func(uri string, wantOK bool) {
					err := policy.Validate(uri)
					if wantOK {
						assert.NoError(GinkgoT(), err, "expected valid but got: %v", err)
					} else {
						assert.Error(GinkgoT(), err, "expected invalid but passed validation")
					}
				},
				// Loopback
				Entry("http 127.0.0.1", "http://127.0.0.1/callback", true),
				Entry("http 127.0.0.1 with port", "http://127.0.0.1:33418/", true),
				Entry("http localhost", "http://localhost:8787/callback", true),
				Entry("http IPv6 loopback", "http://[::1]:9000/cb", true),
				Entry("https localhost", "https://localhost:5173/mcp/callback", true),
				Entry("https 127.0.0.1", "https://127.0.0.1:8443/callback", true),
				Entry("https IPv6 loopback", "https://[::1]:8443/callback", true),

				// HTTPS allowlist
				Entry("exact allowed https host", "https://antigravity.google/oauth-callback", true),
				Entry("exact allowed https host uppercase", "HTTPS://WWW.CURSOR.COM/agents/mcp/oauth/callback", true),
				Entry("exact allowed https host with port", "https://vscode.dev:443/redirect", true),
				Entry("wildcard subdomain direct child", "https://app.example.com/oauth/callback", true),
				Entry("wildcard subdomain nested", "https://sub.dev.example.com/oauth/callback", true),
				Entry("wildcard subdomain numeric label", "https://123.example.com/oauth/callback", true),

				// HTTPS rejections
				Entry("unlisted external https host", "https://untrusted.test/callback", false),
				Entry("bare domain does not match *.example.com", "https://example.com/callback", false),
				Entry("lookalike suffix evilexample.com", "https://evilexample.com/callback", false),
				Entry("lookalike prefix example.com.evil.test", "https://example.com.evil.test/callback", false),
				Entry("malformed wildcard host against *.example.com", "https://*.example.com/callback", false),
				Entry("leading double-dot host against *.example.com", "https://..example.com/callback", false),
				Entry("consecutive dots host against *.example.com", "https://a..example.com/callback", false),
				Entry("leading hyphen label against *.example.com", "https://-bad.example.com/callback", false),
				Entry("non-DNS sub-delim host against *.example.com", "https://foo;bar.example.com/callback", false),
				Entry("non-loopback IP over https", "https://192.0.2.10:8443/callback", false),

				// Non-loopback plain HTTP always rejected (even if host is in HTTPS allowlist)
				Entry("plain http on allowed domain rejected", "http://app.example.com/oauth/callback", false),
				Entry("plain http on external domain rejected", "http://untrusted.test/callback", false),
				Entry("plain http on non-loopback IP rejected", "http://192.0.2.10:8080/callback", false),
				Entry("plain http on 0.0.0.0 rejected", "http://0.0.0.0:8777/mcp/oauth/callback", false),

				// Custom scheme allowlist
				Entry("exact custom scheme path", "cursor://anysphere.cursor-mcp/oauth/callback", true),
				Entry("exact custom scheme path case-insensitive scheme/host", "CURSOR://AnySphere.Cursor-MCP/oauth/callback", true),
				Entry("exact custom scheme rejects sibling path", "cursor://anysphere.cursor-mcp/oauth/callback-evil", false),
				Entry("exact custom scheme rejects sub-path", "cursor://anysphere.cursor-mcp/oauth/callback/extra", false),
				Entry("exact custom scheme rejects encoded slash", "cursor://anysphere.cursor-mcp/oauth%2fcallback", false),
				Entry("exact custom scheme rejects query", "cursor://anysphere.cursor-mcp/oauth/callback?evil=1", false),
				Entry("exact custom scheme rejects bare query mark", "cursor://anysphere.cursor-mcp/oauth/callback?", false),
				Entry("root prefix custom scheme allows dynamic path", "vscode://publisher.extension/mcp/server-a/oauth/callback", true),
				Entry("sub-directory prefix custom scheme allows child path", "vscode://scoped.extension/oauth/callback", true),
				Entry("sub-directory prefix custom scheme rejects query", "vscode://scoped.extension/oauth/callback?a=1", false),
				Entry("sub-directory prefix custom scheme rejects sibling prefix", "vscode://scoped.extension/oauth-evil/callback", false),
				Entry("sub-directory prefix custom scheme rejects encoded slash", "vscode://scoped.extension/oauth%2fcallback", false),
				Entry("authority-only custom scheme allows any path", "myapp://oauth/custom/callback", true),
				Entry("unlisted custom scheme authority rejected", "cursor://anysphere.cursor-retrieval/oauth/callback", false),
				Entry("unlisted custom scheme rejected", "otherapp://mcp-oauth/callback", false),
				Entry("opaque urn oob rejected", "urn:ietf:wg:oauth:2.0:oob", false),

				// Format invariants
				Entry("empty string", "", false),
				Entry("exceeds max length", "http://localhost/"+strings.Repeat("a", oauth.MaxDCRRedirectURILength), false),
				Entry("trailing whitespace", "http://localhost:8080/callback ", false),
				Entry("internal whitespace", "http://localhost:8080/call back", false),
				Entry("no scheme", "example.com/callback", false),
				Entry("http no host", "http:///callback", false),
				Entry("https no host", "https:///callback", false),
				Entry("bracketed localhost on http", "http://[localhost]/callback", false),
				Entry("bracketed IPv4 loopback on http", "http://[127.0.0.1]:8080/callback", false),
				Entry("bracketed allowlisted domain on https", "https://[www.cursor.com]/callback", false),
				Entry("bracketed wildcard domain on https", "https://[app.example.com]/callback", false),
				Entry("bracketed IPv6 with zone ID on http", "http://[::1%25lo0]:8080/callback", false),
				Entry("bracketed IPv4-mapped IPv6 on https", "https://[::ffff:127.0.0.1]/callback", false),
				Entry("file scheme", "file:///etc/passwd", false),
				Entry("data scheme", "data:text/html,<h1>hi</h1>", false),
				Entry("javascript scheme", "javascript:alert(1)", false),
				Entry("vbscript scheme", "vbscript:msgbox(1)", false),
				Entry("ftp scheme", "ftp://example.com/file", false),
				Entry("empty trailing port on http loopback", "http://127.0.0.1:/callback", false),
				Entry("empty trailing port on ipv6 loopback", "http://[::1]:/callback", false),
				Entry("port zero on http loopback", "http://127.0.0.1:0/callback", false),
				Entry("port above 65535 on http loopback", "http://127.0.0.1:65536/callback", false),
				Entry("port above 65535 on https", "https://app.example.com:99999/callback", false),
				Entry("max valid port 65535 on https", "https://app.example.com:65535/callback", true),
				Entry("fragment", "https://app.example.com/callback#section", false),
				Entry("empty fragment", "http://localhost/callback#", false),
				Entry("userinfo", "https://app.example.com@evil.test/callback", false),
				Entry("dot-dot path traversal", "vscode://publisher.extension/../escape", false),
				Entry("percent-encoded dot-dot traversal", "vscode://scoped.extension/oauth/%2e%2e/escape", false),
				Entry("percent-encoded slash dot-dot traversal", "vscode://scoped.extension/oauth/..%2fescape", false),
				Entry("backslash traversal", "vscode://scoped.extension/oauth/..\\escape", false),
				Entry("percent-encoded backslash traversal", "vscode://scoped.extension/oauth/%2e%2e%5cescape", false),
			)
		})
	})
	Describe("MatchRegisteredRedirectURI", func() {
		DescribeTable("cases",
			func(registeredURIs []string, requestURI string, want bool) {
				assert.Equal(GinkgoT(), want, oauth.MatchRegisteredRedirectURI(registeredURIs, requestURI))
			},
			Entry("match first",
				[]string{"https://example.com/callback", "https://other.com/cb"},
				"https://example.com/callback", true),
			Entry("match second",
				[]string{"https://example.com/callback", "https://other.com/cb"},
				"https://other.com/cb", true),
			Entry("no match",
				[]string{"https://example.com/callback"},
				"https://other.com/cb", false),
			Entry("empty list",
				[]string{},
				"https://example.com/callback", false),
			Entry("loopback port ignored",
				[]string{"http://127.0.0.1/callback"},
				"http://127.0.0.1:9999/callback", true),
		)
	})

	Describe("BuildAuthorizationRedirectURL", func() {
		It("sets code and state query params", func() {
			result := oauth.BuildAuthorizationRedirectURL(
				"https://example.com/callback", "mystate", "mycode")
			assert.Equal(GinkgoT(),
				"https://example.com/callback?code=mycode&state=mystate", result)
		})

		It("preserves existing query params", func() {
			result := oauth.BuildAuthorizationRedirectURL(
				"https://example.com/callback?foo=bar", "mystate", "mycode")
			assert.Contains(GinkgoT(), result, "foo=bar")
			assert.Contains(GinkgoT(), result, "code=mycode")
			assert.Contains(GinkgoT(), result, "state=mystate")
		})

		It("omits state when empty", func() {
			result := oauth.BuildAuthorizationRedirectURL(
				"https://example.com/callback", "", "mycode")
			assert.Equal(GinkgoT(),
				"https://example.com/callback?code=mycode", result)
			assert.NotContains(GinkgoT(), result, "state")
		})
	})

	Describe("BuildErrorRedirectURL", func() {
		It("sets error, error_description and state query params", func() {
			result := oauth.BuildErrorRedirectURL(
				"https://example.com/callback", "mystate", "access_denied", "user denied")
			assert.Equal(GinkgoT(),
				"https://example.com/callback?error=access_denied&error_description=user+denied&state=mystate",
				result)
		})

		It("omits state when empty", func() {
			result := oauth.BuildErrorRedirectURL(
				"https://example.com/callback", "", "access_denied", "user denied")
			assert.Equal(GinkgoT(),
				"https://example.com/callback?error=access_denied&error_description=user+denied",
				result)
			assert.NotContains(GinkgoT(), result, "state")
		})
	})

	Describe("MatchRedirectURI", func() {
		DescribeTable("cases",
			func(registeredURI, requestURI string, want bool) {
				assert.Equal(GinkgoT(), want, oauth.MatchRedirectURI(registeredURI, requestURI))
			},
			Entry("exact match",
				"https://example.com/callback", "https://example.com/callback", true),
			Entry("non-loopback different port rejected",
				"https://example.com/callback", "https://example.com:8443/callback", false),
			Entry("127.0.0.1 registered without port, request with port",
				"http://127.0.0.1/callback", "http://127.0.0.1:12345/callback", true),
			Entry("127.0.0.1 registered with port, request with different port",
				"http://127.0.0.1:8080/callback", "http://127.0.0.1:54321/callback", true),
			Entry("127.0.0.1 same port still matches",
				"http://127.0.0.1:8080/callback", "http://127.0.0.1:8080/callback", true),
			Entry("localhost port ignored",
				"http://localhost/callback", "http://localhost:9999/callback", true),
			Entry("IPv6 loopback port ignored",
				"http://[::1]/callback", "http://[::1]:7777/callback", true),
			Entry("loopback different path rejected",
				"http://127.0.0.1/callback", "http://127.0.0.1:8080/other", false),
			Entry("loopback different scheme rejected",
				"https://127.0.0.1/callback", "http://127.0.0.1:8080/callback", false),
			Entry("127.0.0.1 vs localhost rejected",
				"http://127.0.0.1/callback", "http://localhost:8080/callback", false),
			Entry("loopback scheme and host case-insensitive",
				"http://LOCALHOST/callback", "HTTP://localhost:9999/callback", true),
			Entry("loopback path case-sensitive",
				"http://localhost/Callback", "http://localhost:9999/callback", false),
			Entry("loopback identical query matches",
				"http://127.0.0.1/callback?mode=safe", "http://127.0.0.1:8080/callback?mode=safe", true),
			Entry("loopback extra query rejected",
				"http://127.0.0.1/callback", "http://127.0.0.1:8080/callback?injected=1", false),
			Entry("loopback different query rejected",
				"http://127.0.0.1/callback?mode=safe", "http://127.0.0.1:8080/callback?mode=evil", false),
			Entry("loopback bare trailing question mark mismatch rejected",
				"http://127.0.0.1/callback", "http://127.0.0.1:8080/callback?", false),
			Entry("loopback fragment mismatch rejected",
				"http://127.0.0.1/callback", "http://127.0.0.1:8080/callback#frag", false),
			Entry("loopback empty fragment mismatch rejected",
				"http://127.0.0.1/callback", "http://127.0.0.1:8080/callback#", false),
			Entry("loopback userinfo mismatch rejected",
				"http://127.0.0.1/callback", "http://user@127.0.0.1:8080/callback", false),
		)
	})
})
