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
	"errors"
	"net/http/httptest"

	"github.com/gin-gonic/gin"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"go.uber.org/mock/gomock"

	"bkauth/pkg/oauth"
	"bkauth/pkg/realm/blueking"
	"bkauth/pkg/service/mock"
	"bkauth/pkg/service/types"
	"bkauth/pkg/util"
)

var _ = Describe("DeviceAuthorizeRequest.Validate", func() {
	var (
		ctl       *gomock.Controller
		clientSvc *mock.MockOAuthClientService
		c         *gin.Context
		validReq  DeviceAuthorizeRequest
	)

	const clientID = "test-device-client"

	validFlowSpec := types.OAuthClientFlowSpec{
		ID:         clientID,
		Type:       oauth.ClientTypeConfidential,
		GrantTypes: []string{oauth.GrantTypeDeviceCode},
	}

	BeforeEach(func() {
		ctl = gomock.NewController(GinkgoT())
		clientSvc = mock.NewMockOAuthClientService(ctl)

		w := httptest.NewRecorder()
		c, _ = gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("POST", "/device/authorize", nil)
		util.SetRealmName(c, blueking.Name)
		util.SetClientID(c, clientID)

		validReq = DeviceAuthorizeRequest{
			ClientID:  clientID,
			Resources: []string{"gateway:bk-paas/api:get_users"},
		}
	})

	AfterEach(func() {
		ctl.Finish()
	})

	It("should propagate service error from GetFlowSpec", func() {
		clientSvc.EXPECT().GetFlowSpec(gomock.Any(), clientID).Return(
			types.OAuthClientFlowSpec{}, errors.New("db connection failed"),
		)

		err := validReq.Validate(c, clientSvc)

		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("db connection failed"))
	})

	It("should reject unknown client (empty flowSpec.ID)", func() {
		clientSvc.EXPECT().GetFlowSpec(gomock.Any(), clientID).Return(
			types.OAuthClientFlowSpec{}, nil,
		)

		err := validReq.Validate(c, clientSvc)

		Expect(err).To(HaveOccurred())
		oauthErr, ok := oauth.AsOAuthError(err)
		Expect(ok).To(BeTrue())
		Expect(oauthErr.Code).To(Equal(oauth.ErrorCodeInvalidClient))
	})

	It("should reject unsupported grant type", func() {
		spec := validFlowSpec
		spec.GrantTypes = []string{oauth.GrantTypeAuthorizationCode}
		clientSvc.EXPECT().GetFlowSpec(gomock.Any(), clientID).Return(spec, nil)

		err := validReq.Validate(c, clientSvc)

		Expect(err).To(HaveOccurred())
		oauthErr, ok := oauth.AsOAuthError(err)
		Expect(ok).To(BeTrue())
		Expect(oauthErr.Code).To(Equal(oauth.ErrorCodeUnauthorizedClient))
	})

	It("should allow a legacy DCR client when device_code is already registered", func() {
		spec := validFlowSpec
		spec.ID = "dcr_abc123"
		spec.Type = oauth.ClientTypePublic
		util.SetClientID(c, spec.ID)
		validReq.ClientID = spec.ID
		clientSvc.EXPECT().GetFlowSpec(gomock.Any(), spec.ID).Return(spec, nil)

		Expect(validReq.Validate(c, clientSvc)).To(Succeed())
	})

	It("should reject empty resource", func() {
		clientSvc.EXPECT().GetFlowSpec(gomock.Any(), clientID).Return(validFlowSpec, nil)
		validReq.Resources = nil

		err := validReq.Validate(c, clientSvc)

		Expect(err).To(HaveOccurred())
		oauthErr, ok := oauth.AsOAuthError(err)
		Expect(ok).To(BeTrue())
		Expect(oauthErr.Code).To(Equal(oauth.ErrorCodeInvalidTarget))
		Expect(oauthErr.Description).To(ContainSubstring("resource"))
	})

	It("should reject invalid resource format", func() {
		clientSvc.EXPECT().GetFlowSpec(gomock.Any(), clientID).Return(validFlowSpec, nil)
		validReq.Resources = []string{":::invalid"}

		err := validReq.Validate(c, clientSvc)

		Expect(err).To(HaveOccurred())
		oauthErr, ok := oauth.AsOAuthError(err)
		Expect(ok).To(BeTrue())
		Expect(oauthErr.Code).To(Equal(oauth.ErrorCodeInvalidTarget))
		Expect(oauthErr.Description).To(ContainSubstring("resource"))
	})

	It("should accept repeated resource parameters", func() {
		clientSvc.EXPECT().GetFlowSpec(gomock.Any(), clientID).Return(validFlowSpec, nil)
		validReq.Resources = []string{"mcp:s1", "gateway:bk-paas/api:get_users"}

		Expect(validReq.Validate(c, clientSvc)).To(Succeed())
		Expect(validReq.Resources).To(Equal([]string{"mcp:s1", "gateway:bk-paas/api:get_users"}))
	})

	It("should hand the normalized resources to the device code row", func() {
		clientSvc.EXPECT().GetFlowSpec(gomock.Any(), clientID).Return(validFlowSpec, nil)
		validReq.Resources = []string{" mcp:s1 ", "", "gateway:bk-paas/api:get_users", "mcp:s1"}

		Expect(validReq.Validate(c, clientSvc)).To(Succeed())
		Expect(validReq.Resources).To(Equal([]string{"mcp:s1", "gateway:bk-paas/api:get_users"}))
	})

	DescribeTable("should reject wildcard resources for public clients",
		func(pubClientID string, resources []string) {
			spec := validFlowSpec
			spec.ID = pubClientID
			spec.Type = oauth.ClientTypePublic
			util.SetClientID(c, spec.ID)
			validReq.ClientID = spec.ID
			validReq.Resources = resources
			clientSvc.EXPECT().GetFlowSpec(gomock.Any(), spec.ID).Return(spec, nil)

			oauthErr, ok := oauth.AsOAuthError(validReq.Validate(c, clientSvc))
			Expect(ok).To(BeTrue())
			Expect(oauthErr.Code).To(Equal(oauth.ErrorCodeInvalidTarget))
			Expect(oauthErr.Description).To(ContainSubstring("wildcard"))
		},
		Entry("all MCP servers", "dcr_abc123", []string{"mcp:*"}),
		Entry("all APIs of one gateway", "dcr_abc123", []string{"gateway:bk-paas/api:*"}),
		Entry("all APIs of all gateways", "dcr_abc123", []string{"gateway:*/api:*"}),
		Entry("non-DCR public client with wildcard", "bk-gpu-cli", []string{"mcp:*"}),
	)

	It("should accept wildcard resources for confidential clients", func() {
		clientSvc.EXPECT().GetFlowSpec(gomock.Any(), clientID).Return(validFlowSpec, nil)
		validReq.Resources = []string{"mcp:*", "gateway:bk-paas/api:*", "gateway:*/api:*"}

		Expect(validReq.Validate(c, clientSvc)).To(Succeed())
	})

	It("should pass with all valid parameters", func() {
		clientSvc.EXPECT().GetFlowSpec(gomock.Any(), clientID).Return(validFlowSpec, nil)

		err := validReq.Validate(c, clientSvc)

		Expect(err).NotTo(HaveOccurred())
	})
})
