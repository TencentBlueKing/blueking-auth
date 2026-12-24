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

package impls

import (
	"time"

	"bkauth/pkg/cache/memory"
	"bkauth/pkg/cache/redis"
	bkauthredis "bkauth/pkg/redis"
)

const CacheLayer = "Cache"

var (
	LocalAccessAppCache memory.Cache

	AppExistsCache           *redis.Cache
	AppCache                 *redis.Cache
	AccessKeysCache          *redis.Cache
	ConsentCache             *redis.Cache
	AccessTokenCache         *redis.Cache
	PersonalAccessTokenCache *redis.Cache
	ExternalAccessTokenCache *redis.Cache
	OAuthClientFlowSpecCache *redis.Cache
)

// InitCaches : Cache should only know about get/retrieve data
// ! DO NOT CARE ABOUT WHAT THE DATA WILL BE USED FOR
func InitCaches(disabled bool) {
	LocalAccessAppCache = memory.NewCache(
		"access_app",
		disabled,
		retrieveAccessApp,
		12*time.Hour,
		nil,
	)

	AppExistsCache = redis.NewCache(
		bkauthredis.GetDefaultRedisClient(),
		"app_exists",
		5*time.Minute,
	)

	AppCache = redis.NewCache(
		bkauthredis.GetDefaultRedisClient(),
		"app_info",
		5*time.Minute,
	)

	AccessKeysCache = redis.NewCache(
		bkauthredis.GetDefaultRedisClient(),
		// ak = access keys; renamed from access_keys_map to drop the old
		// map[ciphertext]enabled payload, which random nonces made unusable
		"ak",
		5*time.Minute,
	)

	ConsentCache = redis.NewCache(
		bkauthredis.GetDefaultRedisClient(),
		// oc = oauth consent
		"oc",
		10*time.Minute,
	)

	AccessTokenCache = redis.NewCache(
		bkauthredis.GetDefaultRedisClient(),
		// oct = oauth access token
		"oct",
		5*time.Minute,
	)

	PersonalAccessTokenCache = redis.NewCache(
		bkauthredis.GetDefaultRedisClient(),
		// pat = personal access token
		"pat",
		// Expiry stays exact whatever this value is — the entry carries expires_at
		// and IsActive re-evaluates it on every read — so the TTL only bounds how
		// long a revocation can go unnoticed when active invalidation fails or
		// loses the read-through race. Worth weighing before raising it further:
		// unlike an oct entry, whose token dies on its own within hours, a PAT
		// lives for years and revocation is its only kill switch.
		5*time.Minute,
	)

	ExternalAccessTokenCache = redis.NewCache(
		bkauthredis.GetDefaultRedisClient(),
		// exat = external access token
		"exat",
		// Upstream revocations are never pushed to bkauth, so this TTL is the
		// whole revocation delay. Inactive answers share it: the adapter's
		// inactive is taken as final, so a token it called unknown or revoked is
		// not asked about again within the TTL. Expiry needs no TTL of its own:
		// the entry carries exp and IsActive re-evaluates it on every read.
		5*time.Minute,
	)

	OAuthClientFlowSpecCache = redis.NewCache(
		bkauthredis.GetDefaultRedisClient(),
		// ocfs = oauth client flow spec
		"ocfs",
		5*time.Minute,
	)
}
