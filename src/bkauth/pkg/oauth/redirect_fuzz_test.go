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

package oauth_test

import (
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"testing"

	"bkauth/pkg/oauth"
)

// FuzzDCRRedirectURIPolicyValidate verifies that DCRRedirectURIPolicy.Validate
// never panics on arbitrary inputs and that every accepted URI satisfies all
// security invariants.
func FuzzDCRRedirectURIPolicyValidate(f *testing.F) {
	seeds := []string{
		"",
		"http://127.0.0.1:8080/callback",
		"http://localhost/callback",
		"http://[::1]:9000/cb",
		"http://[localhost]/callback",
		"http://[127.0.0.1]:8080/callback",
		"http://[::1%25lo0]:8080/callback",
		"https://app.example.com/oauth/callback",
		"https://[app.example.com]/oauth/callback",
		"https://www.cursor.com/agents/mcp/oauth/callback",
		"cursor://anysphere.cursor-mcp/oauth/callback",
		"cursor://anysphere.cursor-mcp/oauth/callback?evil=1",
		"vscode://publisher.extension/oauth/callback",
		"https://*.example.com/callback",
		"https://..example.com/callback",
		"https://app.example.com@evil.test/callback",
		"http://127.0.0.1:/callback",
		"http://127.0.0.1:65536/callback",
		"vscode://publisher.extension/oauth/%2e%2e/escape",
		"vscode://publisher.extension/oauth/..\\escape",
		"cursor://anysphere.cursor-mcp/oauth%2fcallback",
		"javascript:alert(1)",
		"vbscript:msgbox(1)",
		"http://localhost/callback#",
		"http://localhost/callback ",
	}
	for _, s := range seeds {
		f.Add(s)
	}

	policy, errs := oauth.NewDCRRedirectURIPolicy(
		[]string{"*.example.com", "www.cursor.com"},
		[]string{
			"cursor://anysphere.cursor-mcp/oauth/callback",
			"vscode://publisher.extension/oauth/",
		},
	)
	if len(errs) != 0 {
		f.Fatalf("unexpected policy compilation errors: %v", errs)
	}
	forbidden := []string{"file", "data", "javascript", "vbscript", "ftp"}

	f.Fuzz(func(t *testing.T, raw string) {
		if err := policy.Validate(raw); err != nil {
			return
		}

		if raw == "" || len(raw) > oauth.MaxDCRRedirectURILength {
			t.Fatalf("accepted URI with invalid length: %q", raw)
		}
		if strings.ContainsAny(raw, " \t\r\n#") {
			t.Fatalf("accepted URI containing whitespace or fragment: %q", raw)
		}

		parsed, err := url.Parse(raw)
		if err != nil || parsed.Scheme == "" || parsed.Host == "" {
			t.Fatalf("accepted unparseable or authority-less URI: %q (err=%v)", raw, err)
		}
		if parsed.User != nil || parsed.Fragment != "" {
			t.Fatalf("accepted URI with userinfo or fragment: %q", raw)
		}
		if strings.HasPrefix(parsed.Host, "[") {
			addr, parseErr := netip.ParseAddr(parsed.Hostname())
			if parseErr != nil || !addr.Is6() || addr.Is4In6() || addr.Zone() != "" {
				t.Fatalf("accepted non-IPv6 bracketed host in %q", raw)
			}
		}
		if strings.Contains(parsed.Path, "\\") || slices.Contains(strings.Split(parsed.Path, "/"), "..") {
			t.Fatalf("accepted URI with path traversal characters: %q", raw)
		}

		scheme := strings.ToLower(parsed.Scheme)
		if slices.Contains(forbidden, scheme) {
			t.Fatalf("accepted forbidden scheme %q in %q", scheme, raw)
		}

		switch scheme {
		case "http":
			if !oauth.IsLoopbackHost(parsed.Hostname()) {
				t.Fatalf("accepted non-loopback http URI: %q", raw)
			}
		case "https":
			host := strings.ToLower(parsed.Hostname())
			if !oauth.IsLoopbackHost(host) &&
				host != "www.cursor.com" &&
				!strings.HasSuffix(host, ".example.com") {
				t.Fatalf("accepted unlisted https host %q in %q", host, raw)
			}
		default:
			if parsed.RawQuery != "" || parsed.ForceQuery {
				t.Fatalf("accepted custom scheme URI with query: %q", raw)
			}
			host := strings.ToLower(parsed.Host)
			escapedPath := parsed.EscapedPath()
			okCursor := scheme == "cursor" && host == "anysphere.cursor-mcp" && escapedPath == "/oauth/callback"
			okVSCode := scheme == "vscode" && host == "publisher.extension" && strings.HasPrefix(escapedPath, "/oauth/")
			if !okCursor && !okVSCode {
				t.Fatalf("accepted unlisted custom scheme URI: %q", raw)
			}
		}
	})
}
