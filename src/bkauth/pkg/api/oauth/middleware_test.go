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

	"bkauth/pkg/cache/impls"
	"bkauth/pkg/cache/redis"
	"bkauth/pkg/config"
	"bkauth/pkg/database"
	pkgoauth "bkauth/pkg/oauth"
)

func TestMiddleware(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "OAuth Middleware Suite")
}

var _ = Describe("ClientAuthMiddleware", func() {
	DescribeTable("distinguishes a failed lookup from an unregistered client",
		func(lookupErr error, status int, code string) {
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
			oldDB, oldCache := database.DefaultDBClient, impls.OAuthClientFlowSpecCache
			DeferCleanup(func() {
				database.DefaultDBClient, impls.OAuthClientFlowSpecCache = oldDB, oldCache
			})
			database.DefaultDBClient = &database.DBClient{DB: db}
			impls.OAuthClientFlowSpecCache = redis.NewMockCache(cli, "ocfs", time.Minute)
			query := mock.ExpectQuery("FROM oauth_client").WithArgs("test-client")
			if lookupErr != nil {
				query.WillReturnError(lookupErr)
			} else {
				query.WillReturnRows(sqlmock.NewRows([]string{"id"}))
			}
			mock.ExpectClose()

			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodPost, "/token", strings.NewReader("client_id=test-client"))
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
			errors.New("database unavailable"), http.StatusInternalServerError, pkgoauth.ErrorCodeServerError),
		Entry("client not found", nil, http.StatusUnauthorized, pkgoauth.ErrorCodeInvalidClient),
	)
})

var _ = Describe("authenticateConfidentialClient", func() {
	It("should fail when secret is empty", func() {
		err := authenticateConfidentialClient(nil, "strict_app", "")
		assert.ErrorIs(GinkgoT(), err, pkgoauth.ErrMissingClientSecret)
	})
})
