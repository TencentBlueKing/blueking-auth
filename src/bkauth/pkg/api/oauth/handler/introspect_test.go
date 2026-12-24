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
	"errors"
	"net/http"
	"net/http/httptest"
	"time"

	"github.com/alicebob/miniredis"
	"github.com/gin-gonic/gin"
	goredis "github.com/go-redis/redis/v8"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"bkauth/pkg/cache/impls"
	"bkauth/pkg/cache/redis"
	"bkauth/pkg/config"
	"bkauth/pkg/oauth"
	"bkauth/pkg/service/types"
)

var _ = Describe("handleIntrospectionError", func() {
	It("returns a fixed server error without internal lookup details", func() {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)

		handleIntrospectionError(c, errors.New("database unavailable"))

		Expect(w.Code).To(Equal(http.StatusInternalServerError))
		Expect(w.Body.String()).To(MatchJSON(`{
			"error": "server_error",
			"error_description": "Failed to introspect token"
		}`))
	})
})

var _ = Describe("newActiveIntrospectionResponse", func() {
	var (
		mr        *miniredis.Miniredis
		origCache *redis.Cache
	)

	seedClient := func(clientID, clientType string) {
		spec := types.OAuthClientFlowSpec{ID: clientID, Type: clientType}
		err := impls.OAuthClientFlowSpecCache.Set(
			context.Background(), impls.OAuthClientIDKey{ClientID: clientID}, spec, time.Minute,
		)
		Expect(err).NotTo(HaveOccurred())
	}

	BeforeEach(func() {
		var err error
		mr, err = miniredis.Run()
		Expect(err).NotTo(HaveOccurred())

		origCache = impls.OAuthClientFlowSpecCache
		cli := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
		DeferCleanup(cli.Close)
		impls.OAuthClientFlowSpecCache = redis.NewMockCache(cli, "mockOAuthClientFlowSpec", time.Minute)
	})

	AfterEach(func() {
		impls.OAuthClientFlowSpecCache = origCache
		mr.Close()
	})

	It("should map all fields from ResolvedAccessToken for confidential clients", func() {
		seedClient("my-app", oauth.ClientTypeConfidential)
		token := types.ResolvedAccessToken{
			ClientID:  "my-app",
			RealmName: "blueking",
			Sub:       "sub-1",
			Username:  "admin",
			Audience:  []string{"aud-1", "aud-2"},
			ExpiresAt: 1700000000,
		}

		resp, err := newActiveIntrospectionResponse(context.Background(), token)

		Expect(err).NotTo(HaveOccurred())
		Expect(resp.Active).To(BeTrue())
		Expect(resp.Username).To(Equal("admin"))
		Expect(resp.Sub).To(Equal("sub-1"))
		Expect(resp.Exp).To(Equal(int64(1700000000)))
		Expect(resp.Aud).To(Equal([]string{"aud-1", "aud-2"}))
		Expect(resp.ClientID).To(Equal("my-app"))
		Expect(resp.BkAppCode).To(Equal("my-app"))
	})

	DescribeTable("should derive bk_app_code from the registered client type",
		func(clientID, clientType, expectedAppCode string) {
			seedClient(clientID, clientType)
			token := types.ResolvedAccessToken{
				ClientID: clientID,
				Audience: []string{},
			}

			resp, err := newActiveIntrospectionResponse(context.Background(), token)

			Expect(err).NotTo(HaveOccurred())
			Expect(resp.ClientID).To(Equal(clientID))
			Expect(resp.BkAppCode).To(Equal(expectedAppCode))
		},
		Entry("DCR client", "dcr_abc123", oauth.ClientTypePublic, oauth.PublicAppCode),
		Entry("public CLI", "bk-gpu-cli", oauth.ClientTypePublic, oauth.PublicAppCode),
		Entry("confidential CLI", "bk-gpu-cli", oauth.ClientTypeConfidential, "bk-gpu-cli"),
	)

	DescribeTable("should report reserved identities without an OAuth client lookup",
		func(clientID string) {
			impls.OAuthClientFlowSpecCache = nil
			token := types.ResolvedAccessToken{ClientID: clientID}

			resp, err := newActiveIntrospectionResponse(context.Background(), token)

			Expect(err).NotTo(HaveOccurred())
			Expect(resp.Active).To(BeTrue())
			Expect(resp.ClientID).To(Equal(clientID))
			Expect(resp.BkAppCode).To(Equal(clientID))
		},
		Entry("personal", oauth.PersonalAppCode),
		Entry("public", oauth.PublicAppCode),
	)

	It("should report inactive when the OAuth client is missing", func() {
		ctx := context.Background()
		token := types.ResolvedAccessToken{ClientID: "my-app"}
		key := impls.OAuthClientIDKey{ClientID: token.ClientID}
		Expect(impls.OAuthClientFlowSpecCache.Set(ctx, key, types.OAuthClientFlowSpec{}, time.Minute)).To(Succeed())

		resp, err := newActiveIntrospectionResponse(ctx, token)

		Expect(err).NotTo(HaveOccurred())
		Expect(resp).To(Equal(newInactiveIntrospectionResponse()))
	})

	It("should default nil audience to empty slice", func() {
		seedClient("my-app", oauth.ClientTypeConfidential)
		token := types.ResolvedAccessToken{
			ClientID: "my-app",
		}

		resp, err := newActiveIntrospectionResponse(context.Background(), token)

		Expect(err).NotTo(HaveOccurred())
		Expect(resp.Aud).To(Equal([]string{}))
	})
})

var _ = Describe("resolveAccessToken", func() {
	// No cache is initialised in this suite, so reaching any store would panic:
	// passing proves the token was turned away before a lookup.
	withAdapter := &config.Config{OAuth: config.OAuth{ExternalTokenAdapter: config.ExternalTokenAdapter{
		Enabled:        true,
		TokenPrefixes:  []string{"demo_pat_"},
		MaxTokenLength: 16,
	}}}

	DescribeTable("reports a token nobody owns as not found without a lookup",
		func(cfg *config.Config, raw string) {
			token, err := resolveAccessToken(context.Background(), cfg, "blueking", raw)

			Expect(err).NotTo(HaveOccurred())
			Expect(token).To(Equal(types.ResolvedAccessToken{}))
		},
		Entry("garbage", &config.Config{}, "not-a-token"),
		Entry("malformed native token", withAdapter, "bkp_short"),
		Entry("third-party token with no adapter configured", &config.Config{}, "demo_pat_xxx"),
		Entry("format the adapter is not configured for", withAdapter, "acme_pat_xxx"),
		Entry("configured format over the length limit", withAdapter, "demo_pat_123456789"),
		Entry("JWT with no issuer configured", withAdapter,
			"eyJhbGciOiJSUzI1NiJ9.eyJpc3MiOiJodHRwczovL2lkcC5leGFtcGxlLmNvbSJ9.c2lnbmF0dXJl"),
	)
})

var _ = Describe("newInactiveIntrospectionResponse", func() {
	It("should return inactive response with error details", func() {
		resp := newInactiveIntrospectionResponse()

		Expect(resp.Active).To(BeFalse())
		Expect(resp.Aud).To(Equal([]string{}))
		Expect(resp.Error.Code).To(Equal("invalid_token"))
		Expect(resp.Error.Message).NotTo(BeEmpty())
	})
})
