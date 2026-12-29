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

package types

import "bkauth/pkg/util"

type App struct {
	Code        string `json:"bk_app_code"`
	Name        string `json:"name"`
	Description string `json:"description"`
	TenantMode  string `json:"bk_tenant_mode"`
	TenantID    string `json:"bk_tenant_id"`
}

// AllowsTenant checks a resolved tenant, not an optional request header.
func (a App) AllowsTenant(tenantID string) bool {
	return tenantID != "" && (a.TenantMode == util.TenantModeGlobal ||
		(a.TenantMode == util.TenantModeSingle && a.TenantID == tenantID))
}
