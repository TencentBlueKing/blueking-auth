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

package impls

import (
	"context"
	"errors"
	"time"

	"github.com/alicebob/miniredis"
	goredis "github.com/go-redis/redis/v8"
	. "github.com/onsi/ginkgo/v2"
	"github.com/stretchr/testify/assert"
	"go.uber.org/mock/gomock"

	"bkauth/pkg/cache"
	"bkauth/pkg/cache/redis"
	"bkauth/pkg/oauth"
	"bkauth/pkg/service/mock"
	"bkauth/pkg/service/types"
)

var _ = Describe("OAuthClientFlowSpecCache", func() {
	const clientID = "bk-gpu-cli"
	ctx := context.Background()
	var svc *mock.MockOAuthClientService

	BeforeEach(func() {
		mr, err := miniredis.Run()
		if !assert.NoError(GinkgoT(), err) {
			return
		}
		DeferCleanup(mr.Close)
		cli := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
		DeferCleanup(cli.Close)

		origCache, origRetrieve := OAuthClientFlowSpecCache, retrieveOAuthClientFlowSpec
		DeferCleanup(func() {
			OAuthClientFlowSpecCache, retrieveOAuthClientFlowSpec = origCache, origRetrieve
		})
		OAuthClientFlowSpecCache = redis.NewMockCache(cli, "mockOAuthClientFlowSpec", 5*time.Minute)
		svc = mock.NewMockOAuthClientService(gomock.NewController(GinkgoT()))
		retrieveOAuthClientFlowSpec = func(ctx context.Context, key cache.Key) (interface{}, error) {
			return svc.GetFlowSpec(ctx, key.(OAuthClientIDKey).ClientID)
		}
	})

	It("Key", func() {
		key := OAuthClientIDKey{ClientID: clientID}
		assert.Equal(GinkgoT(), clientID, key.Key())
	})

	DescribeTable("caches the result until explicitly invalidated",
		func(initial types.OAuthClientFlowSpec) {
			svc.EXPECT().GetFlowSpec(gomock.Any(), clientID).Return(initial, nil).Times(1)
			for range 2 {
				spec, err := GetOAuthClientFlowSpec(ctx, clientID)
				assert.NoError(GinkgoT(), err)
				assert.Equal(GinkgoT(), initial, spec)
			}

			assert.NoError(GinkgoT(), DeleteOAuthClientFlowSpecCache(ctx, clientID))
			updated := types.OAuthClientFlowSpec{ID: clientID, Type: oauth.ClientTypePublic}
			svc.EXPECT().GetFlowSpec(gomock.Any(), clientID).Return(updated, nil).Times(1)
			spec, err := GetOAuthClientFlowSpec(ctx, clientID)
			assert.NoError(GinkgoT(), err)
			assert.Equal(GinkgoT(), updated, spec)
		},
		Entry("missing client before registration", types.OAuthClientFlowSpec{}),
		Entry("registered client before a type change", types.OAuthClientFlowSpec{
			ID:           clientID,
			Type:         oauth.ClientTypeConfidential,
			GrantTypes:   []string{oauth.GrantTypeRefreshToken, oauth.GrantTypeDeviceCode},
			RedirectURIs: []string{},
		}),
	)

	It("does not cache lookup failures", func() {
		svc.EXPECT().GetFlowSpec(gomock.Any(), clientID).
			Return(types.OAuthClientFlowSpec{}, errors.New("db error")).Times(2)
		for range 2 {
			_, err := GetOAuthClientFlowSpec(ctx, clientID)
			assert.ErrorContains(GinkgoT(), err, "db error")
		}
	})
})
