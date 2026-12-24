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

package handler

import (
	"context"
	"net/http"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"bkauth/pkg/cache/impls"
	"bkauth/pkg/config"
	"bkauth/pkg/logging"
	"bkauth/pkg/oauth"
	"bkauth/pkg/service/types"
	"bkauth/pkg/util"
)

// IntrospectRequest represents a token introspection request
type IntrospectRequest struct {
	Token string `form:"token" json:"token" binding:"required"`
	// NOTE: token_type_hint (RFC 7662 §2.1) is intentionally omitted for now.
	// Currently only access_token introspection is supported; add this field
	// when refresh_token introspection is needed to optimize lookup dispatch.
	// TokenTypeHint string `form:"token_type_hint" json:"token_type_hint"`
}

// IntrospectionError represents an error in introspection response
type IntrospectionError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// IntrospectionResponse represents the token introspection response
type IntrospectionResponse struct {
	Active   bool     `json:"active"`
	Username string   `json:"username"`
	Sub      string   `json:"sub"`
	Exp      int64    `json:"exp"`
	Aud      []string `json:"aud"`
	// Iat       int64              `json:"iat"`
	// Nbf       int64              `json:"nbf"`
	// Iss       string             `json:"iss"`
	// JTI       string             `json:"jti"`
	// Scope     string             `json:"scope"`
	ClientID  string             `json:"client_id"`
	BkAppCode string             `json:"bk_app_code"`
	TenantID  string             `json:"tenant_id"`
	Error     IntrospectionError `json:"error"`
}

// NewIntrospectHandler creates a handler for the token introspection endpoint.
// Authentication and per-realm authorization are handled by RealmAuthMiddleware.
func NewIntrospectHandler(cfg *config.Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx := c.Request.Context()

		var req IntrospectRequest
		if err := c.ShouldBind(&req); err != nil {
			c.JSON(http.StatusBadRequest, oauth.NewInvalidRequestError("token is required"))
			return
		}

		realmName := util.GetRealmName(c)
		token, err := resolveAccessToken(ctx, cfg, realmName, req.Token)
		if err != nil {
			handleIntrospectionError(c, err)
			return
		}

		// not found (zero-value) or revoked/expired
		if token.ClientID == "" || !token.IsActive() {
			c.JSON(http.StatusOK, newInactiveIntrospectionResponse())
			return
		}

		// RFC 7662: tokens not belonging to the requested realm are invisible
		if token.RealmName != realmName {
			c.JSON(http.StatusOK, newInactiveIntrospectionResponse())
			return
		}

		resp, err := newActiveIntrospectionResponse(ctx, token)
		if err != nil {
			handleIntrospectionError(c, err)
			return
		}

		c.JSON(http.StatusOK, resp)
	}
}

func handleIntrospectionError(c *gin.Context, err error) {
	logging.GetSystemLogger().Error("failed to introspect token",
		zap.String("request_id", util.GetRequestID(c)),
		zap.String("realm_name", util.GetRealmName(c)),
		zap.Error(err),
	)
	c.JSON(http.StatusInternalServerError, oauth.NewServerError("Failed to introspect token"))
}

// resolveAccessToken routes a token by format to the one store that can own it:
// bkauth's own for the native format, the external token adapter for a format
// configured for it. Routing is deterministic and never falls back from one
// store to the other, which would leak native tokens to the adapter and turn
// every garbage token into an outbound call.
//
// A token that nobody owns is reported as inactive, exactly like an unknown one:
// RFC 7662 mandates inactive for unknown tokens, and answering 400 here would
// hand the caller a way to tell "well-formed but unknown" apart from
// "malformed". The format checks therefore change no observable response — their
// only effect is keeping garbage away from Redis, MySQL and the adapter.
func resolveAccessToken(
	ctx context.Context, cfg *config.Config, realmName, raw string,
) (types.ResolvedAccessToken, error) {
	// bkauth native token
	if oauth.IsAcceptedTokenFormat(raw) {
		return resolveNativeAccessToken(ctx, raw)
	}
	// third-party token
	if cfg.OAuth.ExternalTokenAdapter.IsAcceptedTokenFormat(raw) {
		return impls.GetExternalAccessToken(ctx, realmName, raw)
	}
	return types.ResolvedAccessToken{}, nil
}

// resolveNativeAccessToken dispatches on the token's family code so that each
// family is looked up in its own store. The raw token never leaves this layer —
// only its hash is passed down. The type code is a routing hint only: it sits
// outside the checksum's scope, so a tampered code merely routes to the wrong
// store where it misses and reports inactive. The hash lookup remains the sole
// authority.
func resolveNativeAccessToken(ctx context.Context, raw string) (types.ResolvedAccessToken, error) {
	tokenHash := oauth.HashToken(raw)
	if oauth.IsPersonalToken(raw) {
		return impls.GetPersonalAccessTokenByTokenHash(ctx, tokenHash)
	}
	return impls.GetAccessTokenByTokenHash(ctx, tokenHash)
}

func newActiveIntrospectionResponse(
	ctx context.Context, token types.ResolvedAccessToken,
) (IntrospectionResponse, error) {
	bkAppCode := token.ClientID
	// For native tokens, only PATs use "personal" instead of a registered client_id.
	// The extra "public" check is for external tokens: the adapter returns either
	// "personal" or "public" as the gateway identity, neither of which needs a lookup.
	if token.ClientID != oauth.PersonalAppCode && token.ClientID != oauth.PublicAppCode {
		clientSpec, err := impls.GetOAuthClientFlowSpec(ctx, token.ClientID)
		if err != nil {
			return IntrospectionResponse{}, err
		}
		if clientSpec.ID == "" {
			return newInactiveIntrospectionResponse(), nil
		}
		if clientSpec.IsPublic() {
			bkAppCode = oauth.PublicAppCode
		}
	}

	aud := token.Audience
	if aud == nil {
		aud = []string{}
	}

	return IntrospectionResponse{
		Active:    true,
		Username:  token.Username,
		Sub:       token.Sub,
		Exp:       token.ExpiresAt,
		Aud:       aud,
		ClientID:  token.ClientID,
		BkAppCode: bkAppCode,
		TenantID:  token.TenantID,
	}, nil
}

func newInactiveIntrospectionResponse() IntrospectionResponse {
	return IntrospectionResponse{
		Active: false,
		Aud:    []string{},
		Error: IntrospectionError{
			Code:    "invalid_token",
			Message: "the access token provided is not found, expired, revoked, malformed, or invalid for other reasons",
		},
	}
}
