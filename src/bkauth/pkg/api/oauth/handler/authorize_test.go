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
	"fmt"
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

var _ = Describe("AuthorizeRequest.Validate", func() {
	var (
		ctl       *gomock.Controller
		clientSvc *mock.MockOAuthClientService
		c         *gin.Context
		validReq  AuthorizeRequest
	)

	validFlowSpec := types.OAuthClientFlowSpec{
		ID:           "test-client",
		Type:         oauth.ClientTypeConfidential,
		GrantTypes:   []string{oauth.GrantTypeAuthorizationCode},
		RedirectURIs: []string{"https://example.com/callback"},
	}

	BeforeEach(func() {
		ctl = gomock.NewController(GinkgoT())
		clientSvc = mock.NewMockOAuthClientService(ctl)

		w := httptest.NewRecorder()
		c, _ = gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("GET", "/authorize", nil)
		util.SetRealmName(c, blueking.Name)

		validReq = AuthorizeRequest{
			ClientID:            "test-client",
			RedirectURI:         "https://example.com/callback",
			ResponseType:        oauth.ResponseTypeCode,
			State:               "random-state",
			CodeChallenge:       "challenge123",
			CodeChallengeMethod: oauth.CodeChallengeMethodS256,
			Resources:           []string{"gateway:bk-paas/api:get_users"},
		}
	})

	AfterEach(func() {
		ctl.Finish()
	})

	// --- Phase 1: canRedirect=false ---

	It("should reject empty client_id (before calling service)", func() {
		validReq.ClientID = ""
		canRedirect, err := validReq.Validate(c, clientSvc)

		Expect(canRedirect).To(BeFalse())
		Expect(err).To(HaveOccurred())
		oauthErr, ok := oauth.AsOAuthError(err)
		Expect(ok).To(BeTrue())
		Expect(oauthErr.Code).To(Equal(oauth.ErrorCodeInvalidRequest))
	})

	It("should propagate service error from GetFlowSpec", func() {
		clientSvc.EXPECT().GetFlowSpec(gomock.Any(), "test-client").Return(
			types.OAuthClientFlowSpec{}, errors.New("db connection failed"),
		)

		canRedirect, err := validReq.Validate(c, clientSvc)

		Expect(canRedirect).To(BeFalse())
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("db connection failed"))
	})

	It("should reject unknown client (empty flowSpec.ID)", func() {
		clientSvc.EXPECT().GetFlowSpec(gomock.Any(), "test-client").Return(
			types.OAuthClientFlowSpec{}, nil,
		)

		canRedirect, err := validReq.Validate(c, clientSvc)

		Expect(canRedirect).To(BeFalse())
		Expect(err).To(HaveOccurred())
		oauthErr, ok := oauth.AsOAuthError(err)
		Expect(ok).To(BeTrue())
		Expect(oauthErr.Code).To(Equal(oauth.ErrorCodeInvalidClient))
	})

	It("should reject empty redirect_uri", func() {
		clientSvc.EXPECT().GetFlowSpec(gomock.Any(), "test-client").Return(validFlowSpec, nil)
		validReq.RedirectURI = ""

		canRedirect, err := validReq.Validate(c, clientSvc)

		Expect(canRedirect).To(BeFalse())
		Expect(err).To(HaveOccurred())
		oauthErr, ok := oauth.AsOAuthError(err)
		Expect(ok).To(BeTrue())
		Expect(oauthErr.Code).To(Equal(oauth.ErrorCodeInvalidRequest))
	})

	It("should reject unregistered redirect_uri", func() {
		clientSvc.EXPECT().GetFlowSpec(gomock.Any(), "test-client").Return(validFlowSpec, nil)
		validReq.RedirectURI = "https://evil.com/callback"

		canRedirect, err := validReq.Validate(c, clientSvc)

		Expect(canRedirect).To(BeFalse())
		Expect(err).To(HaveOccurred())
		oauthErr, ok := oauth.AsOAuthError(err)
		Expect(ok).To(BeTrue())
		Expect(oauthErr.Code).To(Equal(oauth.ErrorCodeInvalidRedirectURI))
	})

	// --- Phase 2: canRedirect=true ---

	It("should reject unsupported grant type", func() {
		spec := validFlowSpec
		spec.GrantTypes = []string{oauth.GrantTypeDeviceCode}
		clientSvc.EXPECT().GetFlowSpec(gomock.Any(), "test-client").Return(spec, nil)

		canRedirect, err := validReq.Validate(c, clientSvc)

		Expect(canRedirect).To(BeTrue())
		Expect(err).To(HaveOccurred())
		oauthErr, ok := oauth.AsOAuthError(err)
		Expect(ok).To(BeTrue())
		Expect(oauthErr.Code).To(Equal(oauth.ErrorCodeUnauthorizedClient))
	})

	It("should reject non-code response_type", func() {
		clientSvc.EXPECT().GetFlowSpec(gomock.Any(), "test-client").Return(validFlowSpec, nil)
		validReq.ResponseType = "token"

		canRedirect, err := validReq.Validate(c, clientSvc)

		Expect(canRedirect).To(BeTrue())
		Expect(err).To(HaveOccurred())
		oauthErr, ok := oauth.AsOAuthError(err)
		Expect(ok).To(BeTrue())
		Expect(oauthErr.Code).To(Equal(oauth.ErrorCodeUnsupportedResponseType))
	})

	It("should reject empty state for confidential client", func() {
		clientSvc.EXPECT().GetFlowSpec(gomock.Any(), "test-client").Return(validFlowSpec, nil)
		validReq.State = ""

		canRedirect, err := validReq.Validate(c, clientSvc)

		Expect(canRedirect).To(BeTrue())
		Expect(err).To(HaveOccurred())
		oauthErr, ok := oauth.AsOAuthError(err)
		Expect(ok).To(BeTrue())
		Expect(oauthErr.Code).To(Equal(oauth.ErrorCodeInvalidRequest))
		Expect(oauthErr.Description).To(ContainSubstring("state"))
	})

	It("should accept empty state for public client", func() {
		publicClientID := "bk-preci-cli"
		publicFlowSpec := types.OAuthClientFlowSpec{
			ID:           publicClientID,
			Type:         oauth.ClientTypePublic,
			GrantTypes:   []string{oauth.GrantTypeAuthorizationCode},
			RedirectURIs: []string{"https://example.com/callback"},
		}
		clientSvc.EXPECT().GetFlowSpec(gomock.Any(), publicClientID).Return(publicFlowSpec, nil)

		validReq.ClientID = publicClientID
		validReq.State = ""

		canRedirect, err := validReq.Validate(c, clientSvc)

		Expect(canRedirect).To(BeTrue())
		Expect(err).NotTo(HaveOccurred())
	})

	It("should reject empty code_challenge", func() {
		clientSvc.EXPECT().GetFlowSpec(gomock.Any(), "test-client").Return(validFlowSpec, nil)
		validReq.CodeChallenge = ""

		canRedirect, err := validReq.Validate(c, clientSvc)

		Expect(canRedirect).To(BeTrue())
		Expect(err).To(HaveOccurred())
		oauthErr, ok := oauth.AsOAuthError(err)
		Expect(ok).To(BeTrue())
		Expect(oauthErr.Code).To(Equal(oauth.ErrorCodeInvalidRequest))
		Expect(oauthErr.Description).To(ContainSubstring("code_challenge"))
	})

	It("should reject empty code_challenge_method", func() {
		clientSvc.EXPECT().GetFlowSpec(gomock.Any(), "test-client").Return(validFlowSpec, nil)
		validReq.CodeChallengeMethod = ""

		canRedirect, err := validReq.Validate(c, clientSvc)

		Expect(canRedirect).To(BeTrue())
		Expect(err).To(HaveOccurred())
		oauthErr, ok := oauth.AsOAuthError(err)
		Expect(ok).To(BeTrue())
		Expect(oauthErr.Code).To(Equal(oauth.ErrorCodeInvalidRequest))
		Expect(oauthErr.Description).To(ContainSubstring("code_challenge_method"))
	})

	It("should reject unsupported code_challenge_method", func() {
		clientSvc.EXPECT().GetFlowSpec(gomock.Any(), "test-client").Return(validFlowSpec, nil)
		validReq.CodeChallengeMethod = "RS256"

		canRedirect, err := validReq.Validate(c, clientSvc)

		Expect(canRedirect).To(BeTrue())
		Expect(err).To(HaveOccurred())
		oauthErr, ok := oauth.AsOAuthError(err)
		Expect(ok).To(BeTrue())
		Expect(oauthErr.Code).To(Equal(oauth.ErrorCodeInvalidRequest))
		Expect(oauthErr.Description).To(ContainSubstring("code_challenge_method"))
	})

	DescribeTable("should require explicit S256 for public clients",
		func(clientID, method string) {
			spec := validFlowSpec
			spec.ID = clientID
			spec.Type = oauth.ClientTypePublic
			clientSvc.EXPECT().GetFlowSpec(gomock.Any(), spec.ID).Return(spec, nil)
			validReq.ClientID = spec.ID
			validReq.CodeChallengeMethod = method

			canRedirect, err := validReq.Validate(c, clientSvc)

			Expect(canRedirect).To(BeTrue())
			oauthErr, ok := oauth.AsOAuthError(err)
			Expect(ok).To(BeTrue())
			Expect(oauthErr.Code).To(Equal(oauth.ErrorCodeInvalidRequest))
			Expect(oauthErr.Description).To(ContainSubstring("code_challenge_method"))
		},
		Entry("plain (DCR)", "dcr_abc123", oauth.CodeChallengeMethodPlain),
		Entry("missing method (DCR)", "dcr_abc123", ""),
		Entry("incorrect case (DCR)", "dcr_abc123", "s256"),
		Entry("plain (non-DCR public)", "bk-preci-cli", oauth.CodeChallengeMethodPlain),
	)

	It("should reject plain code_challenge_method for a confidential client", func() {
		clientSvc.EXPECT().GetFlowSpec(gomock.Any(), "test-client").Return(validFlowSpec, nil)
		validReq.CodeChallengeMethod = oauth.CodeChallengeMethodPlain

		canRedirect, err := validReq.Validate(c, clientSvc)

		Expect(canRedirect).To(BeTrue())
		Expect(err).To(HaveOccurred())
	})

	It("uses the registered client ID for the consent session", func() {
		validReq.ClientID = "TEST-CLIENT"
		clientSvc.EXPECT().GetFlowSpec(gomock.Any(), validReq.ClientID).Return(validFlowSpec, nil)
		_, err := validReq.Validate(c, clientSvc)
		Expect(err).NotTo(HaveOccurred())
		Expect(validReq.ClientID).To(Equal(validFlowSpec.ID))
	})

	It("should reject empty resource", func() {
		clientSvc.EXPECT().GetFlowSpec(gomock.Any(), "test-client").Return(validFlowSpec, nil)
		validReq.Resources = nil

		canRedirect, err := validReq.Validate(c, clientSvc)

		Expect(canRedirect).To(BeTrue())
		Expect(err).To(HaveOccurred())
		oauthErr, ok := oauth.AsOAuthError(err)
		Expect(ok).To(BeTrue())
		Expect(oauthErr.Code).To(Equal(oauth.ErrorCodeInvalidTarget))
		Expect(oauthErr.Description).To(ContainSubstring("resource"))
	})

	It("should reject more resources than the bound allows", func() {
		clientSvc.EXPECT().GetFlowSpec(gomock.Any(), "test-client").Return(validFlowSpec, nil)
		validReq.Resources = nil
		for i := 0; i <= oauth.MaxResourceCount; i++ {
			validReq.Resources = append(validReq.Resources, fmt.Sprintf("mcp:s%d", i))
		}

		canRedirect, err := validReq.Validate(c, clientSvc)

		Expect(canRedirect).To(BeTrue())
		Expect(err).To(HaveOccurred())
		oauthErr, ok := oauth.AsOAuthError(err)
		Expect(ok).To(BeTrue())
		Expect(oauthErr.Code).To(Equal(oauth.ErrorCodeInvalidTarget))
		Expect(oauthErr.Description).To(ContainSubstring("resource"))
	})

	It("should reject invalid resource format", func() {
		clientSvc.EXPECT().GetFlowSpec(gomock.Any(), "test-client").Return(validFlowSpec, nil)
		validReq.Resources = []string{":::invalid"}

		canRedirect, err := validReq.Validate(c, clientSvc)

		Expect(canRedirect).To(BeTrue())
		Expect(err).To(HaveOccurred())
		oauthErr, ok := oauth.AsOAuthError(err)
		Expect(ok).To(BeTrue())
		Expect(oauthErr.Code).To(Equal(oauth.ErrorCodeInvalidTarget))
		Expect(oauthErr.Description).To(ContainSubstring("resource"))
	})

	DescribeTable("should reject wildcard resources for public clients",
		func(clientID string, resources []string) {
			spec := validFlowSpec
			spec.ID = clientID
			spec.Type = oauth.ClientTypePublic
			clientSvc.EXPECT().GetFlowSpec(gomock.Any(), spec.ID).Return(spec, nil)
			validReq.ClientID = spec.ID
			validReq.Resources = resources

			canRedirect, err := validReq.Validate(c, clientSvc)

			Expect(canRedirect).To(BeTrue())
			oauthErr, ok := oauth.AsOAuthError(err)
			Expect(ok).To(BeTrue())
			Expect(oauthErr.Code).To(Equal(oauth.ErrorCodeInvalidTarget))
			Expect(oauthErr.Description).To(ContainSubstring("wildcard"))
		},
		Entry("all MCP servers", "dcr_abc123", []string{"mcp:*"}),
		Entry("MCP wildcard URL", "dcr_abc123", []string{"https://bk.example.com/mcp-servers/*/sse"}),
		Entry("all APIs of one gateway", "dcr_abc123", []string{"gateway:bk-paas/api:*"}),
		Entry("all APIs of all gateways", "dcr_abc123", []string{"gateway:*/api:*"}),
		Entry("mixed concrete and wildcard", "dcr_abc123", []string{"mcp:s1", "gateway:bk-paas/api:*"}),
		Entry("non-DCR public client with wildcard", "bk-preci-cli", []string{"mcp:*"}),
	)

	It("should accept wildcard resources for confidential clients", func() {
		clientSvc.EXPECT().GetFlowSpec(gomock.Any(), "test-client").Return(validFlowSpec, nil)
		validReq.Resources = []string{"mcp:*", "gateway:bk-paas/api:*", "gateway:*/api:*"}

		canRedirect, err := validReq.Validate(c, clientSvc)

		Expect(canRedirect).To(BeTrue())
		Expect(err).NotTo(HaveOccurred())
	})

	It("should pass with all valid parameters", func() {
		clientSvc.EXPECT().GetFlowSpec(gomock.Any(), "test-client").Return(validFlowSpec, nil)

		canRedirect, err := validReq.Validate(c, clientSvc)

		Expect(canRedirect).To(BeTrue())
		Expect(err).NotTo(HaveOccurred())
	})

	It("should accept repeated resource parameters", func() {
		clientSvc.EXPECT().GetFlowSpec(gomock.Any(), "test-client").Return(validFlowSpec, nil)
		validReq.Resources = []string{"mcp:s1", "gateway:bk-paas/api:get_users"}

		canRedirect, err := validReq.Validate(c, clientSvc)

		Expect(canRedirect).To(BeTrue())
		Expect(err).NotTo(HaveOccurred())
		Expect(validReq.Resources).To(Equal([]string{"mcp:s1", "gateway:bk-paas/api:get_users"}))
	})

	It("should hand the normalized resources to the consent session", func() {
		clientSvc.EXPECT().GetFlowSpec(gomock.Any(), "test-client").Return(validFlowSpec, nil)
		validReq.Resources = []string{" mcp:s1 ", "", "gateway:bk-paas/api:get_users", "mcp:s1"}

		canRedirect, err := validReq.Validate(c, clientSvc)

		Expect(canRedirect).To(BeTrue())
		Expect(err).NotTo(HaveOccurred())
		Expect(validReq.Resources).To(Equal([]string{"mcp:s1", "gateway:bk-paas/api:get_users"}))
	})
})
