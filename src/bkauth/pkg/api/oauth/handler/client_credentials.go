// Copyright (c) Tencent. Licensed under the MIT License.

package handler

import (
	"context"
	"net/http"

	"github.com/gin-gonic/gin"

	"bkauth/pkg/api/common"
	"bkauth/pkg/cache/impls"
	"bkauth/pkg/config"
	"bkauth/pkg/oauth"
	"bkauth/pkg/service"
	"bkauth/pkg/service/types"
	"bkauth/pkg/util"
)

func handleClientCredentialsGrant(c *gin.Context, cfg *config.Config, req TokenRequest) {
	ctx := c.Request.Context()
	clientID := util.GetClientID(c)
	realmName := util.GetRealmName(c)
	audience, validationErr := clientCredentialsAudience(ctx, realmName, req.Resources)
	if validationErr != nil {
		c.JSON(http.StatusBadRequest, validationErr)
		return
	}

	app, err := impls.GetApp(ctx, clientID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, oauth.NewServerError("Failed to load application"))
		return
	}
	if app.Code != clientID {
		c.JSON(http.StatusUnauthorized, oauth.NewInvalidClientError("Application not found"))
		return
	}
	tenantID, validationErr := clientCredentialsTenant(
		cfg.EnableMultiTenantMode, app, c.Request.Header.Values("X-Bk-Tenant-ID"),
	)
	if validationErr != nil {
		c.JSON(http.StatusBadRequest, validationErr)
		return
	}

	ttl, _ := cfg.OAuth.ResolveTokenTTL(realmName, clientID)
	token, err := service.NewOAuthTokenService().IssueTokenForClientCredentials(
		ctx, realmName, clientID, tenantID, audience, ttl,
	)
	if err != nil {
		c.JSON(http.StatusInternalServerError, oauth.NewServerError("Failed to issue application token"))
		return
	}
	c.JSON(http.StatusOK, TokenResponse{
		AccessToken: token.AccessToken,
		TokenType:   oauth.TokenTypeBearer,
		ExpiresIn:   token.ExpiresIn,
	})
}

func clientCredentialsAudience(
	ctx context.Context, realmName string, resources []string,
) ([]string, *oauth.OAuthError) {
	realm := oauth.GetRealm(realmName)
	// Only an omitted resource may select the realm's explicit wildcards.
	// Never widen a blank or invalid selection, or treat an empty aud as unrestricted.
	if len(resources) == 0 {
		var defaults []string
		for _, resourceType := range realm.GrantableResourceTypes() {
			if resourceType.Audience != "" && realm.IsWildcardAudience(resourceType.Audience) {
				defaults = append(defaults, resourceType.Audience)
			}
		}
		if len(defaults) == 0 {
			return nil, oauth.NewInvalidTargetError("resource is required for this realm")
		}
		return defaults, nil
	}
	resources, err := oauth.NormalizeResources(resources)
	if err != nil {
		return nil, oauth.NewInvalidTargetError(err.Error())
	}
	// Resource indicators restrict the token, not the application's API
	// permissions. The gateway still checks the AppCode against each API.
	audience, err := realm.ExtractAudiences(ctx, resources)
	if err != nil || len(audience) == 0 {
		return nil, oauth.NewInvalidTargetError("Invalid resource for this realm")
	}
	return audience, nil
}

func clientCredentialsTenant(multiTenant bool, app types.App, headers []string) (string, *oauth.OAuthError) {
	if !multiTenant {
		return util.TenantIDDefault, nil
	}
	if len(headers) == 0 && app.TenantMode == util.TenantModeSingle && app.TenantID != "" {
		return app.TenantID, nil
	}
	if len(headers) != 1 || !common.ValidTenantIDRegex.MatchString(headers[0]) {
		return "", oauth.NewInvalidRequestError("A valid X-Bk-Tenant-ID is required")
	}
	if !app.AllowsTenant(headers[0]) {
		return "", oauth.NewInvalidRequestError("X-Bk-Tenant-ID does not match application tenant")
	}
	return headers[0], nil
}
