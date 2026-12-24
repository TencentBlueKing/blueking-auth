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
	BeforeEach(func() {
		cli := newTestRedisClient()
		OAuthClientFlowSpecCache = redis.NewMockCache(cli, "mockOAuthClientFlowSpec", 5*time.Minute)
	})

	It("Key", func() {
		key := OAuthClientIDKey{ClientID: "bk-gpu-cli"}
		assert.Equal(GinkgoT(), "bk-gpu-cli", key.Key())
	})

	Context("GetOAuthClientFlowSpec", func() {
		var ctl *gomock.Controller
		BeforeEach(func() {
			ctl = gomock.NewController(GinkgoT())
		})
		AfterEach(func() {
			ctl.Finish()
		})

		It("ok", func() {
			mockSvc := mock.NewMockOAuthClientService(ctl)
			mockSvc.EXPECT().
				GetFlowSpec(gomock.Any(), "bk-gpu-cli").
				Return(types.OAuthClientFlowSpec{
					ID:           "bk-gpu-cli",
					Type:         oauth.ClientTypePublic,
					GrantTypes:   []string{oauth.GrantTypeRefreshToken, oauth.GrantTypeDeviceCode},
					RedirectURIs: []string{},
				}, nil).
				Times(1)

			origRetrieve := retrieveOAuthClientFlowSpec
			retrieveOAuthClientFlowSpec = func(ctx context.Context, key cache.Key) (interface{}, error) {
				k := key.(OAuthClientIDKey)
				return mockSvc.GetFlowSpec(ctx, k.ClientID)
			}
			defer func() { retrieveOAuthClientFlowSpec = origRetrieve }()

			spec, err := GetOAuthClientFlowSpec(context.Background(), "bk-gpu-cli")
			assert.NoError(GinkgoT(), err)
			assert.Equal(GinkgoT(), "bk-gpu-cli", spec.ID)
			assert.Equal(GinkgoT(), oauth.ClientTypePublic, spec.Type)
			assert.True(GinkgoT(), spec.IsPublic())
			assert.Equal(GinkgoT(), []string{oauth.GrantTypeRefreshToken, oauth.GrantTypeDeviceCode}, spec.GrantTypes)

			// Second read should hit Redis cache without calling service again.
			spec2, err := GetOAuthClientFlowSpec(context.Background(), "bk-gpu-cli")
			assert.NoError(GinkgoT(), err)
			assert.Equal(GinkgoT(), spec, spec2)
		})

		It("error", func() {
			mockSvc := mock.NewMockOAuthClientService(ctl)
			mockSvc.EXPECT().
				GetFlowSpec(gomock.Any(), "bk-gpu-cli").
				Return(types.OAuthClientFlowSpec{}, errors.New("db error")).
				AnyTimes()

			origRetrieve := retrieveOAuthClientFlowSpec
			retrieveOAuthClientFlowSpec = func(ctx context.Context, key cache.Key) (interface{}, error) {
				k := key.(OAuthClientIDKey)
				return mockSvc.GetFlowSpec(ctx, k.ClientID)
			}
			defer func() { retrieveOAuthClientFlowSpec = origRetrieve }()

			_, err := GetOAuthClientFlowSpec(context.Background(), "bk-gpu-cli")
			assert.Error(GinkgoT(), err)
		})

		It("not found returns zero value", func() {
			mockSvc := mock.NewMockOAuthClientService(ctl)
			mockSvc.EXPECT().
				GetFlowSpec(gomock.Any(), "nonexistent").
				Return(types.OAuthClientFlowSpec{}, nil).
				AnyTimes()

			origRetrieve := retrieveOAuthClientFlowSpec
			retrieveOAuthClientFlowSpec = func(ctx context.Context, key cache.Key) (interface{}, error) {
				k := key.(OAuthClientIDKey)
				return mockSvc.GetFlowSpec(ctx, k.ClientID)
			}
			defer func() { retrieveOAuthClientFlowSpec = origRetrieve }()

			spec, err := GetOAuthClientFlowSpec(context.Background(), "nonexistent")
			assert.NoError(GinkgoT(), err)
			assert.Equal(GinkgoT(), "", spec.ID)
		})
	})

	It("DeleteOAuthClientFlowSpecCache", func() {
		err := DeleteOAuthClientFlowSpecCache(context.Background(), "bk-gpu-cli")
		assert.NoError(GinkgoT(), err)
	})
})
