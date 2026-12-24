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

	"bkauth/pkg/cache"
	"bkauth/pkg/errorx"
	"bkauth/pkg/service"
	"bkauth/pkg/service/types"
)

type OAuthClientIDKey struct {
	ClientID string
}

var retrieveOAuthClientFlowSpec = func(ctx context.Context, key cache.Key) (interface{}, error) {
	k := key.(OAuthClientIDKey)

	svc := service.NewOAuthClientService()
	return svc.GetFlowSpec(ctx, k.ClientID)
}

func (k OAuthClientIDKey) Key() string {
	return k.ClientID
}

func GetOAuthClientFlowSpec(
	ctx context.Context, clientID string,
) (spec types.OAuthClientFlowSpec, err error) {
	key := OAuthClientIDKey{
		ClientID: clientID,
	}

	err = OAuthClientFlowSpecCache.GetInto(ctx, key, &spec, retrieveOAuthClientFlowSpec)
	if err != nil {
		err = errorx.Wrapf(err, CacheLayer, "GetOAuthClientFlowSpec",
			"OAuthClientFlowSpecCache.GetInto clientID=`%s` fail", clientID)
		return spec, err
	}

	return spec, nil
}

// DeleteOAuthClientFlowSpecCache invalidates both registered and missing clients.
// TODO: Call this from the client management handlers after a successful create,
// update, or delete so cached misses and stale grants do not survive the change.
func DeleteOAuthClientFlowSpecCache(ctx context.Context, clientID string) error {
	key := OAuthClientIDKey{
		ClientID: clientID,
	}
	return OAuthClientFlowSpecCache.Delete(ctx, key)
}
