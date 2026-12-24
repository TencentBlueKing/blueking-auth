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

package config

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	"github.com/stretchr/testify/assert"

	"bkauth/pkg/oauth"
)

const jwtIssuer = "https://idp.example.com"

// buildJWT assembles a JWT with a fixed signature segment; the format check
// never verifies it.
func buildJWT(header, payload string) string {
	enc := base64.RawURLEncoding
	return enc.EncodeToString([]byte(header)) + "." + enc.EncodeToString([]byte(payload)) + ".c2lnbmF0dXJl"
}

func validExternalTokenAdapter() ExternalTokenAdapter {
	return ExternalTokenAdapter{
		Enabled:       true,
		Endpoint:      "https://adapter.example.com/v1/introspect",
		ClientID:      "bkauth",
		ClientSecret:  "secret",
		TokenPrefixes: []string{"demo_pat_", "acme_"},
	}
}

func buildOAuthWithOverrides(overrides []TokenTTLOverride) *OAuth {
	o := &OAuth{
		AccessTokenTTL:    int64(7200),
		RefreshTokenTTL:   int64(2592000),
		TokenTTLOverrides: overrides,
		tokenTTLMap:       make(map[tokenTTLKey]*TokenTTLOverride, len(overrides)),
	}
	for i := range overrides {
		ov := &o.TokenTTLOverrides[i]
		o.tokenTTLMap[tokenTTLKey{RealmName: ov.RealmName, ClientID: ov.ClientID}] = ov
	}
	return o
}

var _ = Describe("OAuth Config", func() {
	Describe("ResolveTokenTTL", func() {
		It("should return global defaults when no overrides configured", func() {
			o := buildOAuthWithOverrides(nil)
			at, rt := o.ResolveTokenTTL("blueking", "some_app")
			assert.Equal(GinkgoT(), int64(7200), at)
			assert.Equal(GinkgoT(), int64(2592000), rt)
		})

		It("should return exact match override", func() {
			o := buildOAuthWithOverrides([]TokenTTLOverride{
				{RealmName: "blueking", ClientID: "my_app", AccessTokenTTL: 3600, RefreshTokenTTL: 86400},
			})

			at, rt := o.ResolveTokenTTL("blueking", "my_app")
			assert.Equal(GinkgoT(), int64(3600), at)
			assert.Equal(GinkgoT(), int64(86400), rt)

			at, rt = o.ResolveTokenTTL("blueking", "other_app")
			assert.Equal(GinkgoT(), int64(7200), at)
			assert.Equal(GinkgoT(), int64(2592000), rt)
		})

		It("should apply realm wildcard override", func() {
			o := buildOAuthWithOverrides([]TokenTTLOverride{
				{RealmName: "bk-devops", ClientID: "*", AccessTokenTTL: 1800, RefreshTokenTTL: 604800},
			})

			at, rt := o.ResolveTokenTTL("bk-devops", "any_client")
			assert.Equal(GinkgoT(), int64(1800), at)
			assert.Equal(GinkgoT(), int64(604800), rt)

			at, rt = o.ResolveTokenTTL("blueking", "any_client")
			assert.Equal(GinkgoT(), int64(7200), at)
			assert.Equal(GinkgoT(), int64(2592000), rt)
		})

		It("should let exact match override wildcard", func() {
			o := buildOAuthWithOverrides([]TokenTTLOverride{
				{RealmName: "blueking", ClientID: "*", AccessTokenTTL: 3600, RefreshTokenTTL: 604800},
				{RealmName: "blueking", ClientID: "special_app", AccessTokenTTL: 900},
			})

			// exact match: accessTTL=900 from exact, refreshTTL=604800 inherited from wildcard
			at, rt := o.ResolveTokenTTL("blueking", "special_app")
			assert.Equal(GinkgoT(), int64(900), at)
			assert.Equal(GinkgoT(), int64(604800), rt)

			at, rt = o.ResolveTokenTTL("blueking", "normal_app")
			assert.Equal(GinkgoT(), int64(3600), at)
			assert.Equal(GinkgoT(), int64(604800), rt)
		})

		It("should fall back to global default for unset fields in partial override", func() {
			o := buildOAuthWithOverrides([]TokenTTLOverride{
				{RealmName: "blueking", ClientID: "my_app", AccessTokenTTL: 1800},
			})

			at, rt := o.ResolveTokenTTL("blueking", "my_app")
			assert.Equal(GinkgoT(), int64(1800), at)
			assert.Equal(GinkgoT(), int64(2592000), rt)
		})

		It("should return global defaults when tokenTTLMap is nil", func() {
			o := &OAuth{AccessTokenTTL: 7200, RefreshTokenTTL: 2592000}
			at, rt := o.ResolveTokenTTL("blueking", "any")
			assert.Equal(GinkgoT(), int64(7200), at)
			assert.Equal(GinkgoT(), int64(2592000), rt)
		})
	})

	Describe("IsIntrospectAllowed", func() {
		buildOAuthWithIntrospectAllowed := func(entries []IntrospectAllowedAppCode) *OAuth {
			o := &OAuth{
				IntrospectAllowedAppCodes: entries,
				introspectAllowedMap:      make(map[IntrospectAllowedAppCode]struct{}, len(entries)),
			}
			for _, e := range entries {
				o.introspectAllowedMap[IntrospectAllowedAppCode{RealmName: e.RealmName, AppCode: e.AppCode}] = struct{}{}
			}
			return o
		}

		It("should deny all when no entries configured", func() {
			o := buildOAuthWithIntrospectAllowed(nil)
			assert.False(GinkgoT(), o.IsIntrospectAllowed("blueking", "any_app"))
			assert.False(GinkgoT(), o.IsIntrospectAllowed("bk-devops", "any_app"))
		})

		It("should deny all when introspectAllowedMap is nil", func() {
			o := &OAuth{}
			assert.False(GinkgoT(), o.IsIntrospectAllowed("blueking", "any_app"))
		})

		It("should match exact (realm, appCode)", func() {
			o := buildOAuthWithIntrospectAllowed([]IntrospectAllowedAppCode{
				{RealmName: "blueking", AppCode: "bk_apigateway"},
			})
			assert.True(GinkgoT(), o.IsIntrospectAllowed("blueking", "bk_apigateway"))
			assert.False(GinkgoT(), o.IsIntrospectAllowed("bk-devops", "bk_apigateway"))
			assert.False(GinkgoT(), o.IsIntrospectAllowed("blueking", "other_app"))
		})

		It("should support multiple app codes per realm", func() {
			o := buildOAuthWithIntrospectAllowed([]IntrospectAllowedAppCode{
				{RealmName: "blueking", AppCode: "bk_apigateway"},
				{RealmName: "blueking", AppCode: "bk_iam"},
				{RealmName: "bk-devops", AppCode: "bk_devops_gw"},
			})
			assert.True(GinkgoT(), o.IsIntrospectAllowed("blueking", "bk_apigateway"))
			assert.True(GinkgoT(), o.IsIntrospectAllowed("blueking", "bk_iam"))
			assert.False(GinkgoT(), o.IsIntrospectAllowed("blueking", "bk_devops_gw"))
			assert.True(GinkgoT(), o.IsIntrospectAllowed("bk-devops", "bk_devops_gw"))
			assert.False(GinkgoT(), o.IsIntrospectAllowed("bk-devops", "bk_apigateway"))
		})
	})

	Describe("ClientIDAliases", func() {
		It("should return original clientID when no aliases configured", func() {
			o := &OAuth{}
			assert.NoError(GinkgoT(), o.load())

			assert.Equal(GinkgoT(), "old-client", o.ResolveClientIDAlias("bk-devops", "old-client"))
		})

		It("should rewrite matching (realm, clientID) and leave others unchanged", func() {
			o := &OAuth{
				ClientIDAliases: []OAuthClientIDAlias{
					{RealmName: "bk-devops", FromClientID: "old-client", ToClientID: "new-client"},
				},
			}
			assert.NoError(GinkgoT(), o.load())

			assert.Equal(GinkgoT(), "new-client", o.ResolveClientIDAlias("bk-devops", "old-client"))
			assert.Equal(GinkgoT(), "new-client", o.ResolveClientIDAlias("bk-devops", "new-client"))
			assert.Equal(GinkgoT(), "old-client", o.ResolveClientIDAlias("blueking", "old-client"))
		})

		DescribeTable("should reject invalid alias entries",
			func(entries []OAuthClientIDAlias, wantErr string) {
				o := &OAuth{ClientIDAliases: entries}
				assert.ErrorContains(GinkgoT(), o.load(), wantErr)
			},
			Entry("missing realmName",
				[]OAuthClientIDAlias{{FromClientID: "old", ToClientID: "new"}}, "required"),
			Entry("missing fromClientID",
				[]OAuthClientIDAlias{{RealmName: "bk-devops", ToClientID: "new"}}, "required"),
			Entry("missing toClientID",
				[]OAuthClientIDAlias{{RealmName: "bk-devops", FromClientID: "old"}}, "required"),
			Entry("same from and to",
				[]OAuthClientIDAlias{{RealmName: "bk-devops", FromClientID: "same", ToClientID: "same"}}, "must differ"),
			Entry("conflicting targets",
				[]OAuthClientIDAlias{
					{RealmName: "bk-devops", FromClientID: "old", ToClientID: "new-1"},
					{RealmName: "bk-devops", FromClientID: "old", ToClientID: "new-2"},
				}, "conflicting targets"),
		)

		It("should load clientIDAliases from yaml config", func() {
			path := filepath.Join(GinkgoT().TempDir(), "config.yaml")
			content := `
databases:
  - {id: bkauth, host: db.example.com, name: bkauth}
oauth:
  clientIDAliases:
    - realmName: "bk-devops"
      fromClientID: "old-client"
      toClientID: "new-client"
`
			assert.NoError(GinkgoT(), os.WriteFile(path, []byte(content), 0o600))

			cfg, err := LoadFile(path)
			assert.NoError(GinkgoT(), err)
			assert.Equal(GinkgoT(), "new-client", cfg.OAuth.ResolveClientIDAlias("bk-devops", "old-client"))
		})
	})
})

var _ = Describe("ExternalTokenAdapter", func() {
	Describe("load", func() {
		It("fills the defaults", func() {
			a := validExternalTokenAdapter()

			assert.NoError(GinkgoT(), a.load())
			assert.Equal(GinkgoT(), 256, a.MaxTokenLength)
			assert.Equal(GinkgoT(), 2, a.Timeout)
		})

		It("leaves a disabled adapter alone, whatever else is set", func() {
			a := ExternalTokenAdapter{Endpoint: "not a url", TokenPrefixes: []string{"bkp_"}}

			assert.NoError(GinkgoT(), a.load())
			assert.Equal(GinkgoT(), 0, a.MaxTokenLength)
		})

		DescribeTable("rejects an invalid adapter",
			func(mutate func(*ExternalTokenAdapter), wantErr string) {
				a := validExternalTokenAdapter()
				mutate(&a)

				assert.ErrorContains(GinkgoT(), a.load(), wantErr)
			},
			Entry("missing endpoint", func(a *ExternalTokenAdapter) { a.Endpoint = "" }, "endpoint"),
			Entry("relative endpoint", func(a *ExternalTokenAdapter) { a.Endpoint = "/v1/introspect" }, "endpoint"),
			Entry("non-http endpoint", func(a *ExternalTokenAdapter) { a.Endpoint = "ftp://adapter.example.com" }, "endpoint"),
			Entry("endpoint with userinfo",
				func(a *ExternalTokenAdapter) { a.Endpoint = "https://u:p@adapter.example.com/v1/introspect" }, "userinfo"),
			Entry("missing client id", func(a *ExternalTokenAdapter) { a.ClientID = "" }, "clientID"),
			Entry("missing client secret", func(a *ExternalTokenAdapter) { a.ClientSecret = "" }, "clientSecret"),
			Entry("client id with a colon", func(a *ExternalTokenAdapter) { a.ClientID = "bk:auth" }, "must not contain ':'"),
			Entry("negative timeout", func(a *ExternalTokenAdapter) { a.Timeout = -1 }, "timeout"),
			Entry("neither prefixes nor issuers",
				func(a *ExternalTokenAdapter) { a.TokenPrefixes = nil }, "tokenPrefixes or jwtIssuers is required"),
			Entry("empty prefix", func(a *ExternalTokenAdapter) { a.TokenPrefixes = []string{""} }, "must not be empty"),
			Entry("native prefix", func(a *ExternalTokenAdapter) { a.TokenPrefixes = []string{"bkp_"} }, "overlaps"),
			Entry("native prefix in upper case",
				func(a *ExternalTokenAdapter) { a.TokenPrefixes = []string{"BKx_"} }, "overlaps"),
			// "b" matches every bk... string, so a malformed native token would be
			// forwarded just as with a prefix starting with "bk".
			Entry("prefix of the native namespace", func(a *ExternalTokenAdapter) { a.TokenPrefixes = []string{"b"} }, "overlaps"),
			Entry("prefix of the native namespace in upper case",
				func(a *ExternalTokenAdapter) { a.TokenPrefixes = []string{"B"} }, "overlaps"),
			// A one- or two-letter prefix would forward any garbage starting with it.
			Entry("prefix too short", func(a *ExternalTokenAdapter) { a.TokenPrefixes = []string{"ab"} }, "at least 3"),
			Entry("max length not above a prefix",
				func(a *ExternalTokenAdapter) { a.MaxTokenLength = len("demo_pat_") }, "maxTokenLength"),
			Entry("empty issuer", func(a *ExternalTokenAdapter) { a.JWTIssuers = []string{""} }, "must not be empty"),
			Entry("issuer with surrounding whitespace",
				func(a *ExternalTokenAdapter) { a.JWTIssuers = []string{" " + jwtIssuer} }, "whitespace"),
			Entry("negative max JWT length", func(a *ExternalTokenAdapter) { a.MaxJWTLength = -1 }, "maxJWTLength"),
			// With no prefix to compare it against, a negative length would
			// otherwise slip through.
			Entry("negative max token length without prefixes", func(a *ExternalTokenAdapter) {
				a.TokenPrefixes = nil
				a.JWTIssuers = []string{jwtIssuer}
				a.MaxTokenLength = -1
			}, "maxTokenLength -1 must not be negative"),
		)

		It("fills the JWT length default", func() {
			a := validExternalTokenAdapter()
			a.JWTIssuers = []string{jwtIssuer}

			assert.NoError(GinkgoT(), a.load())
			assert.Equal(GinkgoT(), 8192, a.MaxJWTLength)
		})

		It("accepts issuers without prefixes", func() {
			a := validExternalTokenAdapter()
			a.TokenPrefixes = nil
			a.JWTIssuers = []string{jwtIssuer}

			assert.NoError(GinkgoT(), a.load())
		})
	})

	It("accepts a prefix of exactly the minimum length", func() {
		a := validExternalTokenAdapter()
		a.TokenPrefixes = []string{"abc"}

		assert.NoError(GinkgoT(), a.load())
	})

	// The reserved namespace is spelled here and in pkg/oauth separately. If they
	// drift, the validation above stops protecting native tokens; this fails
	// first.
	It("reserves the namespace native tokens are minted in", func() {
		for _, generate := range []func() (string, error){
			oauth.GenerateAccessToken, oauth.GenerateRefreshToken, oauth.GeneratePersonalToken,
		} {
			raw, err := generate()
			assert.NoError(GinkgoT(), err)
			assert.True(GinkgoT(), strings.HasPrefix(raw, reservedNativeTokenPrefix),
				"native token %q is outside the reserved %q namespace", raw, reservedNativeTokenPrefix)
		}
	})

	DescribeTable("IsAcceptedTokenFormat",
		func(raw string, want bool) {
			a := validExternalTokenAdapter()
			a.MaxTokenLength = 20
			assert.NoError(GinkgoT(), a.load())

			assert.Equal(GinkgoT(), want, a.IsAcceptedTokenFormat(raw))
		},
		Entry("first prefix", "demo_pat_abc", true),
		Entry("second prefix", "acme_abc", true),
		Entry("at max length", "demo_pat_"+strings.Repeat("x", 11), true),
		Entry("over max length", "demo_pat_"+strings.Repeat("x", 12), false),
		Entry("prefix only partly present", "demo_abc", false),
		Entry("unconfigured prefix", "other_abc", false),
	)

	Describe("IsAcceptedTokenFormat with JWT issuers", func() {
		const header = `{"alg":"RS256","typ":"at+jwt"}`

		newAdapter := func(prefixes ...string) ExternalTokenAdapter {
			a := validExternalTokenAdapter()
			a.TokenPrefixes = prefixes
			a.JWTIssuers = []string{jwtIssuer, "https://other-idp.example.com"}
			assert.NoError(GinkgoT(), a.load())
			return a
		}

		DescribeTable("routes a JWT by its issuer",
			func(raw string, want bool) {
				a := newAdapter()
				assert.Equal(GinkgoT(), want, a.IsAcceptedTokenFormat(raw))
			},
			Entry("first issuer", buildJWT(header, `{"iss":"`+jwtIssuer+`"}`), true),
			Entry("second issuer", buildJWT(header, `{"iss":"https://other-idp.example.com"}`), true),
			Entry("unconfigured issuer", buildJWT(header, `{"iss":"https://evil.example.com"}`), false),
			// Exact match only: a prefix or suffix of a configured issuer is another issuer.
			Entry("configured issuer as a prefix", buildJWT(header, `{"iss":"`+jwtIssuer+`.evil.com"}`), false),
			Entry("configured issuer with a trailing slash", buildJWT(header, `{"iss":"`+jwtIssuer+`/"}`), false),
			Entry("issuer in another case", buildJWT(header, `{"iss":"HTTPS://IDP.EXAMPLE.COM"}`), false),
			Entry("alg none", buildJWT(`{"alg":"none"}`, `{"iss":"`+jwtIssuer+`"}`), false),
			Entry("no issuer", buildJWT(header, `{"sub":"u1"}`), false),
			Entry("opaque token", "demo_pat_abc", false),
		)

		It("bounds JWTs by maxJWTLength, not maxTokenLength", func() {
			a := newAdapter()
			raw := buildJWT(header, `{"iss":"`+jwtIssuer+`","sub":"`+strings.Repeat("u", 300)+`"}`)
			assert.Greater(GinkgoT(), len(raw), a.MaxTokenLength)

			a.MaxJWTLength = len(raw)
			assert.True(GinkgoT(), a.IsAcceptedTokenFormat(raw))

			a.MaxJWTLength = len(raw) - 1
			assert.False(GinkgoT(), a.IsAcceptedTokenFormat(raw))
		})

		It("keeps prefixed tokens routed alongside JWTs", func() {
			a := newAdapter("demo_pat_")

			assert.True(GinkgoT(), a.IsAcceptedTokenFormat("demo_pat_abc"))
			assert.True(GinkgoT(), a.IsAcceptedTokenFormat(buildJWT(header, `{"iss":"`+jwtIssuer+`"}`)))
		})

		It("routes no JWT when no issuer is configured", func() {
			a := validExternalTokenAdapter()
			assert.NoError(GinkgoT(), a.load())

			assert.False(GinkgoT(), a.IsAcceptedTokenFormat(buildJWT(header, `{"iss":"`+jwtIssuer+`"}`)))
		})

		It("never routes a native token, whatever is configured", func() {
			a := newAdapter("demo_pat_")
			for _, generate := range []func() (string, error){
				oauth.GenerateAccessToken, oauth.GenerateRefreshToken, oauth.GeneratePersonalToken,
			} {
				raw, err := generate()
				assert.NoError(GinkgoT(), err)
				assert.False(GinkgoT(), a.IsAcceptedTokenFormat(raw))
			}
		})
	})

	It("accepts no format when disabled, even with prefixes or issuers configured", func() {
		a := ExternalTokenAdapter{
			TokenPrefixes:  []string{"demo_pat_"},
			MaxTokenLength: 256,
			JWTIssuers:     []string{jwtIssuer},
			MaxJWTLength:   8192,
		}
		assert.NoError(GinkgoT(), a.load())

		assert.False(GinkgoT(), a.IsAcceptedTokenFormat("demo_pat_abc"))
		assert.False(GinkgoT(), a.IsAcceptedTokenFormat(buildJWT(`{"alg":"RS256"}`, `{"iss":"`+jwtIssuer+`"}`)))
	})

	It("is loaded from the config file", func() {
		path := filepath.Join(GinkgoT().TempDir(), "config.yaml")
		content := `
databases:
  - {id: bkauth, host: db.example.com, name: bkauth}
oauth:
  externalTokenAdapter:
    enabled: true
    endpoint: "https://adapter.example.com/v1/introspect"
    clientID: "bkauth"
    clientSecret: "secret"
    tokenPrefixes: ["demo_pat_"]
    jwtIssuers: ["https://idp.example.com"]
    maxJWTLength: 4096
`
		assert.NoError(GinkgoT(), os.WriteFile(path, []byte(content), 0o600))

		cfg, err := LoadFile(path)

		assert.NoError(GinkgoT(), err)
		adapter := cfg.OAuth.ExternalTokenAdapter
		assert.True(GinkgoT(), adapter.IsAcceptedTokenFormat("demo_pat_abc"))
		assert.True(GinkgoT(), adapter.IsAcceptedTokenFormat(buildJWT(`{"alg":"RS256"}`, `{"iss":"https://idp.example.com"}`)))
		assert.Equal(GinkgoT(), 2, adapter.Timeout)
		assert.Equal(GinkgoT(), 4096, adapter.MaxJWTLength)
	})
})

var _ = Describe("DCR redirect_uri allowlist config loading", func() {
	It("leaves allowlists empty when omitted", func() {
		path := filepath.Join(GinkgoT().TempDir(), "config.yaml")
		content := `
databases:
  - {id: bkauth, host: db.example.com, name: bkauth}
oauth:
  dcrEnabled: true
`
		assert.NoError(GinkgoT(), os.WriteFile(path, []byte(content), 0o600))

		cfg, err := LoadFile(path)
		assert.NoError(GinkgoT(), err)
		assert.Empty(GinkgoT(), cfg.OAuth.DCRAllowedRedirectHTTPSHosts)
		assert.Empty(GinkgoT(), cfg.OAuth.DCRAllowedRedirectCustomSchemes)
	})

	It("loads configured HTTPS hosts and custom scheme prefixes from yaml", func() {
		path := filepath.Join(GinkgoT().TempDir(), "config.yaml")
		content := `
databases:
  - {id: bkauth, host: db.example.com, name: bkauth}
oauth:
  dcrEnabled: true
  dcrAllowedRedirectHTTPSHosts:
    - "*.example.com"
    - "www.cursor.com"
  dcrAllowedRedirectCustomSchemes:
    - "cursor://anysphere.cursor-mcp/"
    - "vscode://publisher.extension/"
`
		assert.NoError(GinkgoT(), os.WriteFile(path, []byte(content), 0o600))

		cfg, err := LoadFile(path)
		assert.NoError(GinkgoT(), err)
		assert.Equal(GinkgoT(), []string{"*.example.com", "www.cursor.com"}, cfg.OAuth.DCRAllowedRedirectHTTPSHosts)
		assert.Equal(GinkgoT(),
			[]string{"cursor://anysphere.cursor-mcp/", "vscode://publisher.extension/"},
			cfg.OAuth.DCRAllowedRedirectCustomSchemes,
		)
	})
})
