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
	"errors"
	"fmt"
	"net/url"
	"strings"

	"bkauth/pkg/util"
)

const (
	defaultAccessTokenTTL  int64 = 7200    // 2 hours
	defaultRefreshTokenTTL int64 = 2592000 // 30 days

	defaultExternalTokenMaxLength      = 256
	defaultExternalJWTMaxLength        = 8192
	defaultExternalTokenAdapterTimeout = 2 // seconds
	// minExternalTokenPrefixLength keeps a prefix specific enough to name one
	// vendor's format: a one-letter prefix would forward any garbage starting
	// with that letter to the adapter as a probe.
	minExternalTokenPrefixLength = 3

	reservedNativeTokenPrefix = "bk"
)

// TokenTTLOverride allows overriding the default AccessToken/RefreshToken TTL
// for a specific (RealmName, ClientID) combination.
// ClientID can be "*" to match all clients within a realm.
type TokenTTLOverride struct {
	RealmName       string
	ClientID        string
	AccessTokenTTL  int64
	RefreshTokenTTL int64
}

// tokenTTLKey is the lookup key for pre-computed TTL override map.
type tokenTTLKey struct {
	RealmName string
	ClientID  string
}

// IntrospectAllowedAppCode grants an AppCode access to the introspect
// endpoint for a specific realm (exact match only).
type IntrospectAllowedAppCode struct {
	RealmName string
	AppCode   string
}

// OAuthClientIDAlias rewrites a legacy client_id to its replacement within a
// specific realm at the HTTP entry boundary (exact match only).
//
// Deprecated: temporary compatibility mechanism for retiring legacy client_ids;
// remove after all legacy clients have migrated.
type OAuthClientIDAlias struct {
	RealmName    string
	FromClientID string
	ToClientID   string
}

// clientIDAliasKey is the lookup key for pre-computed client_id alias map.
type clientIDAliasKey struct {
	RealmName string
	ClientID  string
}

// ExternalTokenAdapter is the service that resolves third-party tokens on
// bkauth's behalf. Everything vendor-specific lives behind it; bkauth only
// decides, by format, which tokens to forward, and speaks one protocol to it.
type ExternalTokenAdapter struct {
	Enabled bool
	// Endpoint is the adapter's introspection URL.
	Endpoint string
	// ClientID and ClientSecret authenticate bkauth with HTTP Basic. They are
	// dedicated to the adapter rather than bkauth's own app secret, so a leak on
	// either side stays between the two.
	ClientID     string
	ClientSecret string
	// Timeout is in seconds (default: 2).
	Timeout int

	// TokenPrefixes are the formats forwarded to the adapter.
	TokenPrefixes []string
	// MaxTokenLength bounds the prefixed tokens forwarded (default: 256).
	MaxTokenLength int

	// JWTIssuers are the iss claims, matched exactly, of the JWTs forwarded to
	// the adapter. The claim is read without verifying the signature; verifying
	// it is the adapter's job.
	JWTIssuers []string
	// MaxJWTLength bounds the JWTs forwarded (default: 8192). It is separate from
	// MaxTokenLength because a signed JWT is an order of magnitude longer than
	// an opaque token.
	MaxJWTLength int

	// jwtIssuerSet is pre-computed in load() for O(1) lookups.
	jwtIssuerSet map[string]struct{}
}

// OAuth holds OAuth 2.0 protocol-specific configuration.
type OAuth struct {
	// AccessTokenTTL is the lifetime of access token in seconds (default: 7200)
	AccessTokenTTL int64
	// RefreshTokenTTL is the lifetime of refresh token in seconds (default: 2592000)
	RefreshTokenTTL int64
	// DCREnabled indicates whether Dynamic Client Registration is enabled
	DCREnabled bool
	// DCRAllowedRedirectHTTPSHosts lists HTTPS hosts allowed as redirect_uri during DCR.
	// Supports exact hostnames ("www.cursor.com") and dot-bounded subdomain wildcards
	// ("*.example.com"). When empty, only loopback redirect URIs are accepted.
	DCRAllowedRedirectHTTPSHosts []string
	// DCRAllowedRedirectCustomSchemes lists custom-scheme URI rules allowed as
	// redirect_uri during DCR (e.g., "cursor://anysphere.cursor-mcp/",
	// "vscode://publisher.extension/").
	DCRAllowedRedirectCustomSchemes []string
	// DefaultRealmName is used for backward-compatible endpoints that don't specify a realm.
	DefaultRealmName string
	// IntrospectAllowedAppCodes controls which AppCodes may call the introspect
	// endpoint, on a per-realm basis (exact match only).
	// If empty, all requests are denied.
	IntrospectAllowedAppCodes []IntrospectAllowedAppCode
	// ClientIDAliases rewrites retiring client_ids to their replacement at the
	// OAuth HTTP entry points on a per-realm basis (exact match only).
	//
	// Deprecated: temporary compatibility config; remove once legacy clients migrate.
	ClientIDAliases []OAuthClientIDAlias
	// TokenTTLOverrides allows per-(realm, clientID) TTL configuration.
	// Lookup priority: exact (realm, clientID) > realm wildcard (realm, "*") > global default.
	TokenTTLOverrides []TokenTTLOverride
	// ExternalTokenAdapter resolves third-party tokens for introspection.
	// Default: disabled (native tokens only).
	ExternalTokenAdapter ExternalTokenAdapter

	// tokenTTLMap is pre-computed in Load() for O(1) lookups.
	tokenTTLMap map[tokenTTLKey]*TokenTTLOverride
	// introspectAllowedMap is pre-computed in Load() for O(1) lookups.
	introspectAllowedMap map[IntrospectAllowedAppCode]struct{}
	// clientIDAliasMap maps (realm, fromClientID) -> toClientID.
	clientIDAliasMap map[clientIDAliasKey]string
}

// load fills the defaults, pre-computes the lookup maps and validates the
// external token adapter.
func (o *OAuth) load() error {
	if o.AccessTokenTTL == 0 {
		o.AccessTokenTTL = defaultAccessTokenTTL
	}
	if o.RefreshTokenTTL == 0 {
		o.RefreshTokenTTL = defaultRefreshTokenTTL
	}

	o.tokenTTLMap = make(map[tokenTTLKey]*TokenTTLOverride, len(o.TokenTTLOverrides))
	for i := range o.TokenTTLOverrides {
		ov := &o.TokenTTLOverrides[i]
		o.tokenTTLMap[tokenTTLKey{RealmName: ov.RealmName, ClientID: ov.ClientID}] = ov
	}

	o.introspectAllowedMap = make(map[IntrospectAllowedAppCode]struct{}, len(o.IntrospectAllowedAppCodes))
	for _, entry := range o.IntrospectAllowedAppCodes {
		o.introspectAllowedMap[entry] = struct{}{}
	}

	if err := o.loadClientIDAliases(); err != nil {
		return err
	}

	return o.ExternalTokenAdapter.load()
}

func (o *OAuth) loadClientIDAliases() error {
	o.clientIDAliasMap = make(map[clientIDAliasKey]string, len(o.ClientIDAliases))
	for i, alias := range o.ClientIDAliases {
		if alias.RealmName == "" || alias.FromClientID == "" || alias.ToClientID == "" {
			return fmt.Errorf(
				"oauth.clientIDAliases[%d]: realmName, fromClientID, and toClientID are required", i,
			)
		}
		if alias.FromClientID == alias.ToClientID {
			return fmt.Errorf(
				"oauth.clientIDAliases[%d]: fromClientID and toClientID must differ (%q)", i, alias.FromClientID,
			)
		}
		key := clientIDAliasKey{RealmName: alias.RealmName, ClientID: alias.FromClientID}
		if existing, exists := o.clientIDAliasMap[key]; exists && existing != alias.ToClientID {
			return fmt.Errorf(
				"oauth.clientIDAliases[%d]: conflicting targets for (%q, %q): %q vs %q",
				i, alias.RealmName, alias.FromClientID, existing, alias.ToClientID,
			)
		}
		o.clientIDAliasMap[key] = alias.ToClientID
	}
	return nil
}

// ResolveTokenTTL returns the effective (accessTokenTTL, refreshTokenTTL) for the
// given realm and clientID. Lookup priority:
//  1. Exact match: (realmName, clientID)
//  2. Realm wildcard: (realmName, "*")
//  3. Global defaults: OAuth.AccessTokenTTL / OAuth.RefreshTokenTTL
//
// Within each level, only non-zero override values replace the inherited value.
func (o *OAuth) ResolveTokenTTL(realmName, clientID string) (accessTTL, refreshTTL int64) {
	accessTTL = o.AccessTokenTTL
	refreshTTL = o.RefreshTokenTTL

	if o.tokenTTLMap == nil {
		return accessTTL, refreshTTL
	}

	if ov, ok := o.tokenTTLMap[tokenTTLKey{RealmName: realmName, ClientID: "*"}]; ok {
		if ov.AccessTokenTTL > 0 {
			accessTTL = ov.AccessTokenTTL
		}
		if ov.RefreshTokenTTL > 0 {
			refreshTTL = ov.RefreshTokenTTL
		}
	}

	if ov, ok := o.tokenTTLMap[tokenTTLKey{RealmName: realmName, ClientID: clientID}]; ok {
		if ov.AccessTokenTTL > 0 {
			accessTTL = ov.AccessTokenTTL
		}
		if ov.RefreshTokenTTL > 0 {
			refreshTTL = ov.RefreshTokenTTL
		}
	}

	return accessTTL, refreshTTL
}

// IsIntrospectAllowed reports whether the given appCode is allowed to call
// the introspect endpoint for the specified realm.
// Returns false when no entries are configured (deny by default).
func (o *OAuth) IsIntrospectAllowed(realmName, appCode string) bool {
	_, ok := o.introspectAllowedMap[IntrospectAllowedAppCode{RealmName: realmName, AppCode: appCode}]
	return ok
}

// ResolveClientIDAlias maps a retiring client_id to its replacement within
// realmName, or returns clientID unchanged when no alias applies.
//
// Deprecated: temporary compatibility helper; remove together with ClientIDAliases.
func (o *OAuth) ResolveClientIDAlias(realmName, clientID string) string {
	if target, ok := o.clientIDAliasMap[clientIDAliasKey{RealmName: realmName, ClientID: clientID}]; ok {
		return target
	}
	return clientID
}

// IsAcceptedTokenFormat reports whether raw has a format the adapter is
// configured for. Only such tokens may leave bkauth; anything else is never
// sent as a probe. Like oauth.IsAcceptedTokenFormat it is a pure string check:
// a token that passes may still be unknown, expired or revoked.
//
// Two formats are recognized: a configured prefix, or a JWT whose unverified
// iss is a configured issuer. Both lead to the same adapter, so a token
// matching both is no ambiguity.
func (a *ExternalTokenAdapter) IsAcceptedTokenFormat(raw string) bool {
	if !a.Enabled {
		return false
	}
	return a.hasAcceptedPrefix(raw) || a.isAcceptedJWT(raw)
}

func (a *ExternalTokenAdapter) hasAcceptedPrefix(raw string) bool {
	if len(raw) > a.MaxTokenLength {
		return false
	}
	for _, prefix := range a.TokenPrefixes {
		if strings.HasPrefix(raw, prefix) {
			return true
		}
	}
	return false
}

// isAcceptedJWT never accepts a native token: a native token is "bk", a type
// code, '_' and base62 characters, so it has no '.', while a JWT always has two
// (between its base64url segments).
func (a *ExternalTokenAdapter) isAcceptedJWT(raw string) bool {
	if len(a.jwtIssuerSet) == 0 || len(raw) > a.MaxJWTLength {
		return false
	}
	iss, ok := util.PeekUnverifiedJWTIssuer(raw)
	if !ok {
		return false
	}
	_, ok = a.jwtIssuerSet[iss]
	return ok
}

// load fills the defaults, pre-computes the issuer set and validates an
// enabled adapter.
func (a *ExternalTokenAdapter) load() error {
	if !a.Enabled {
		return nil
	}
	if a.MaxTokenLength == 0 {
		a.MaxTokenLength = defaultExternalTokenMaxLength
	}
	if a.MaxJWTLength == 0 {
		a.MaxJWTLength = defaultExternalJWTMaxLength
	}
	if a.Timeout == 0 {
		a.Timeout = defaultExternalTokenAdapterTimeout
	}

	if err := a.validate(); err != nil {
		return fmt.Errorf("oauth.externalTokenAdapter: %w", err)
	}

	a.jwtIssuerSet = make(map[string]struct{}, len(a.JWTIssuers))
	for _, iss := range a.JWTIssuers {
		a.jwtIssuerSet[iss] = struct{}{}
	}
	return nil
}

func (a *ExternalTokenAdapter) validate() error {
	u, err := url.Parse(a.Endpoint)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return fmt.Errorf("endpoint %q must be an absolute http(s) URL", a.Endpoint)
	}
	// The endpoint is quoted in logs and errors; credentials embedded in it would
	// travel along. They belong in clientID / clientSecret.
	if u.User != nil {
		return errors.New("endpoint must not carry userinfo")
	}
	if a.ClientID == "" || a.ClientSecret == "" {
		return errors.New("clientID and clientSecret are required")
	}
	// HTTP Basic splits user-id from password at the first colon (RFC 7617), so
	// the adapter would read a different client id than the one configured.
	if strings.Contains(a.ClientID, ":") {
		return fmt.Errorf("clientID %q must not contain ':'", a.ClientID)
	}
	if a.Timeout < 0 {
		return fmt.Errorf("timeout %d must not be negative", a.Timeout)
	}

	if len(a.TokenPrefixes) == 0 && len(a.JWTIssuers) == 0 {
		return errors.New("tokenPrefixes or jwtIssuers is required")
	}
	if err := a.validateTokenPrefixes(); err != nil {
		return err
	}
	return a.validateJWTIssuers()
}

func (a *ExternalTokenAdapter) validateTokenPrefixes() error {
	if a.MaxTokenLength < 0 {
		return fmt.Errorf("maxTokenLength %d must not be negative", a.MaxTokenLength)
	}
	for i, prefix := range a.TokenPrefixes {
		if prefix == "" {
			return fmt.Errorf("tokenPrefixes[%d] must not be empty", i)
		}
		// Native tokens are bk[orps]_...; reserving the whole bk namespace keeps
		// a native token, even a malformed one, from ever being forwarded,
		// whatever formats come later. A prefix of "bk" itself (e.g. "b") would
		// claim the namespace just as one starting with it would.
		lower := strings.ToLower(prefix)
		if strings.HasPrefix(lower, reservedNativeTokenPrefix) || strings.HasPrefix(reservedNativeTokenPrefix, lower) {
			return fmt.Errorf("tokenPrefixes[%d] %q overlaps the %q namespace reserved for native tokens",
				i, prefix, reservedNativeTokenPrefix)
		}
		if len(prefix) < minExternalTokenPrefixLength {
			return fmt.Errorf("tokenPrefixes[%d] %q must be at least %d characters",
				i, prefix, minExternalTokenPrefixLength)
		}
		if a.MaxTokenLength <= len(prefix) {
			return fmt.Errorf("maxTokenLength %d must exceed the length of prefix %q", a.MaxTokenLength, prefix)
		}
	}
	return nil
}

func (a *ExternalTokenAdapter) validateJWTIssuers() error {
	if a.MaxJWTLength < 0 {
		return fmt.Errorf("maxJWTLength %d must not be negative", a.MaxJWTLength)
	}
	for i, iss := range a.JWTIssuers {
		if iss == "" {
			return fmt.Errorf("jwtIssuers[%d] must not be empty", i)
		}
		// Issuers are matched exactly, so a stray space from the config file
		// would silently match nothing.
		if strings.TrimSpace(iss) != iss {
			return fmt.Errorf("jwtIssuers[%d] %q must not have surrounding whitespace", i, iss)
		}
	}
	return nil
}
