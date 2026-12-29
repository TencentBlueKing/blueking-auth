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
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/alicebob/miniredis"
	"github.com/gin-gonic/gin"
	goredis "github.com/go-redis/redis/v8"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/stretchr/testify/assert"

	"bkauth/pkg/app"
	"bkauth/pkg/cache/impls"
	"bkauth/pkg/cache/redis"
	"bkauth/pkg/config"
	"bkauth/pkg/cryptography"
	"bkauth/pkg/database"
	pkgoauth "bkauth/pkg/oauth"
	"bkauth/pkg/service/types"
	"bkauth/pkg/util"
)

func TestMiddleware(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "OAuth Middleware Suite")
}

var _ = Describe("ClientAuthMiddleware", func() {
	DescribeTable("authenticates only enabled confidential client keys",
		func(clientID string, basic, enabled bool, secret string, allowed bool) {
			t := GinkgoT()
			mr, err := miniredis.Run()
			if !assert.NoError(t, err) {
				return
			}
			DeferCleanup(mr.Close)
			cli := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
			DeferCleanup(cli.Close)
			oldSpecs, oldKeys := impls.OAuthClientFlowSpecCache, impls.AccessKeysCache
			oldCrypto := cryptography.AppSecretCrypto
			DeferCleanup(func() {
				impls.OAuthClientFlowSpecCache, impls.AccessKeysCache = oldSpecs, oldKeys
				cryptography.AppSecretCrypto = oldCrypto
			})
			assert.NoError(t, cryptography.Init(strings.Repeat("k", 32), strings.Repeat("n", 12)))
			encrypted, err := app.EncryptSecret("test-secret")
			assert.NoError(t, err)
			impls.OAuthClientFlowSpecCache = redis.NewMockCache(cli, "ocfs", time.Minute)
			impls.AccessKeysCache = redis.NewMockCache(cli, "ak", time.Minute)
			ctx := context.Background()
			assert.NoError(t, impls.OAuthClientFlowSpecCache.Set(ctx, impls.OAuthClientIDKey{ClientID: clientID},
				types.OAuthClientFlowSpec{ID: "app", Type: pkgoauth.ClientTypeConfidential}, time.Minute))
			assert.NoError(t, impls.AccessKeysCache.Set(ctx, impls.AccessKeysKey{AppCode: "app"},
				[]types.EncryptedAccessKey{{AppSecret: encrypted, Enabled: enabled}}, time.Minute))

			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			body := "grant_type=client_credentials"
			if !basic {
				body += "&client_id=" + clientID + "&client_secret=" + secret
			}
			c.Request = httptest.NewRequest(http.MethodPost, "/token", strings.NewReader(body))
			c.Request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			if basic {
				c.Request.SetBasicAuth(clientID, secret)
			}
			ClientAuthMiddleware(&config.Config{})(c)
			assert.Equal(t, !allowed, c.IsAborted())
			if allowed {
				assert.Equal(t, "app", util.GetClientID(c))
			} else {
				assert.Equal(t, http.StatusUnauthorized, w.Code)
				assert.Empty(t, util.GetClientID(c))
			}
		},
		Entry("basic only", "app", true, true, "test-secret", true),
		Entry("form", "app", false, true, "test-secret", true),
		Entry("uses the registered ID after a case-insensitive lookup", "App", true, true, "test-secret", true),
		Entry("disabled", "app", true, false, "test-secret", false),
		Entry("mismatch", "app", false, true, "incorrect", false),
	)

	DescribeTable("distinguishes client lookup failures from authentication failures",
		func(lookupErr, keyErr error, status int, code string) {
			t := GinkgoT()
			mr, err := miniredis.Run()
			if !assert.NoError(t, err) {
				return
			}
			DeferCleanup(mr.Close)
			cli := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
			DeferCleanup(cli.Close)
			db, mock := database.NewMockSqlxDB()
			DeferCleanup(mock.ExpectationsWereMet)
			DeferCleanup(db.Close)
			oldDB, oldCache, oldKeys := database.DefaultDBClient, impls.OAuthClientFlowSpecCache, impls.AccessKeysCache
			DeferCleanup(func() {
				database.DefaultDBClient, impls.OAuthClientFlowSpecCache = oldDB, oldCache
				impls.AccessKeysCache = oldKeys
			})
			database.DefaultDBClient = &database.DBClient{DB: db}
			impls.OAuthClientFlowSpecCache = redis.NewMockCache(cli, "ocfs", time.Minute)
			impls.AccessKeysCache = redis.NewMockCache(cli, "ak", time.Minute)
			query := mock.ExpectQuery("FROM oauth_client").WithArgs("test-client")
			if lookupErr != nil {
				query.WillReturnError(lookupErr)
			} else if keyErr != nil {
				query.WillReturnRows(sqlmock.NewRows([]string{"id", "type", "redirect_uris"}).
					AddRow("test-client", "confidential", "[]"))
				mock.ExpectQuery("FROM access_key").WithArgs("test-client").WillReturnError(keyErr)
			} else {
				query.WillReturnRows(sqlmock.NewRows([]string{"id"}))
			}
			mock.ExpectClose()

			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodPost, "/token", nil)
			c.Request.SetBasicAuth("test-client", "test-secret")
			c.Request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			ClientAuthMiddleware(&config.Config{})(c)

			assert.True(t, c.IsAborted())
			assert.Equal(t, status, w.Code)
			var resp pkgoauth.OAuthError
			assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
			assert.Equal(t, code, resp.Code)
			assert.NotContains(t, resp.Description, "database unavailable")
		},
		Entry("lookup failure",
			errors.New("database unavailable"), nil, http.StatusInternalServerError, pkgoauth.ErrorCodeServerError),
		Entry("client not found", nil, nil, http.StatusUnauthorized, pkgoauth.ErrorCodeInvalidClient),
		Entry("credential lookup failure",
			nil, errors.New("database unavailable"), http.StatusUnauthorized, pkgoauth.ErrorCodeInvalidClient),
	)
})

var _ = Describe("authenticateConfidentialClient", func() {
	It("should fail when secret is empty", func() {
		err := authenticateConfidentialClient(nil, "strict_app", "")
		assert.ErrorIs(GinkgoT(), err, pkgoauth.ErrMissingClientSecret)
	})
})
