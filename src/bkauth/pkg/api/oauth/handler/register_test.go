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
	"fmt"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"bkauth/pkg/oauth"
)

var _ = Describe("ClientRegistrationRequest.Validate", func() {
	var defaultPolicy *oauth.DCRRedirectURIPolicy

	It("should reject blank client_name (whitespace only)", func() {
		req := ClientRegistrationRequest{
			ClientName:   "   ",
			RedirectURIs: []string{"http://localhost:8080/cb"},
		}

		err := req.Validate(defaultPolicy)

		Expect(err).To(HaveOccurred())
		oauthErr, ok := oauth.AsOAuthError(err)
		Expect(ok).To(BeTrue())
		Expect(oauthErr.Code).To(Equal(oauth.ErrorCodeInvalidRequest))
	})

	It("should default grant_types to authorization_code + refresh_token", func() {
		req := ClientRegistrationRequest{
			ClientName:   "My App",
			RedirectURIs: []string{"http://localhost:8080/cb"},
		}

		err := req.Validate(defaultPolicy)

		Expect(err).NotTo(HaveOccurred())
		Expect(req.GrantTypes).To(Equal([]string{
			oauth.GrantTypeAuthorizationCode,
			oauth.GrantTypeRefreshToken,
		}))
	})

	DescribeTable("should reject invalid DCR grants",
		func(grants []string) {
			req := ClientRegistrationRequest{
				ClientName:   "My App",
				RedirectURIs: []string{"http://localhost:8080/cb"},
				GrantTypes:   grants,
			}

			oauthErr, ok := oauth.AsOAuthError(req.Validate(defaultPolicy))
			Expect(ok).To(BeTrue())
			Expect(oauthErr.Code).To(Equal(oauth.ErrorCodeInvalidClientMetadata))
		},
		Entry("unknown grant", []string{"implicit"}),
		Entry("refresh without authorization code", []string{oauth.GrantTypeRefreshToken}),
		Entry("device code alone", []string{oauth.GrantTypeDeviceCode}),
		Entry("device code mixed with allowed grants", []string{
			oauth.GrantTypeAuthorizationCode, oauth.GrantTypeRefreshToken, oauth.GrantTypeDeviceCode,
		}),
	)

	It("should deduplicate grant_types", func() {
		req := ClientRegistrationRequest{
			ClientName:   "My App",
			RedirectURIs: []string{"http://localhost:8080/cb"},
			GrantTypes: []string{
				oauth.GrantTypeAuthorizationCode, oauth.GrantTypeRefreshToken, oauth.GrantTypeAuthorizationCode,
			},
		}

		err := req.Validate(defaultPolicy)

		Expect(err).NotTo(HaveOccurred())
		Expect(req.GrantTypes).To(Equal([]string{oauth.GrantTypeAuthorizationCode, oauth.GrantTypeRefreshToken}))
	})

	It("should reject invalid logo_uri", func() {
		req := ClientRegistrationRequest{
			ClientName:   "My App",
			RedirectURIs: []string{"http://localhost:8080/cb"},
			LogoURI:      "ftp://invalid.com/logo.png",
		}

		err := req.Validate(defaultPolicy)

		Expect(err).To(HaveOccurred())
		oauthErr, ok := oauth.AsOAuthError(err)
		Expect(ok).To(BeTrue())
		Expect(oauthErr.Code).To(Equal(oauth.ErrorCodeInvalidClientMetadata))
	})

	DescribeTable("should reject disallowed redirect_uris under default loopback-only policy",
		func(uris []string) {
			req := ClientRegistrationRequest{
				ClientName:   "My App",
				RedirectURIs: uris,
			}

			err := req.Validate(defaultPolicy)

			Expect(err).To(HaveOccurred())
			oauthErr, ok := oauth.AsOAuthError(err)
			Expect(ok).To(BeTrue())
			Expect(oauthErr.Code).To(Equal(oauth.ErrorCodeInvalidRedirectURI))
		},
		Entry("malformed URI", []string{"not-a-url"}),
		Entry("unlisted external https", []string{"https://evil.com/cb"}),
		Entry("non-loopback plain http", []string{"http://evil.com/cb"}),
		Entry("unlisted custom scheme", []string{"cursor://anysphere.cursor-mcp/oauth/callback"}),
		Entry("mixed array with one disallowed URI fails whole request", []string{
			"http://localhost:8787/callback",
			"https://evil.com/cb",
		}),
	)

	It("should accept allowlisted external https and custom scheme URIs", func() {
		policy, errs := oauth.NewDCRRedirectURIPolicy(
			[]string{"*.example.com", "www.cursor.com"},
			[]string{"cursor://anysphere.cursor-mcp/"},
		)
		Expect(errs).To(BeEmpty())

		req := ClientRegistrationRequest{
			ClientName: "Cursor",
			RedirectURIs: []string{
				"cursor://anysphere.cursor-mcp/oauth/callback",
				"https://www.cursor.com/agents/mcp/oauth/callback",
				"https://app.example.com/oauth/callback",
				"http://localhost:8787/callback",
			},
		}

		Expect(req.Validate(policy)).To(Succeed())
	})

	It("should reject when distinct redirect_uris exceed maximum count", func() {
		uris := make([]string, 0, oauth.MaxDCRRedirectURICount+1)
		for i := 0; i <= oauth.MaxDCRRedirectURICount; i++ {
			uris = append(uris, fmt.Sprintf("http://127.0.0.1:%d/cb", 8000+i))
		}
		req := ClientRegistrationRequest{
			ClientName:   "My App",
			RedirectURIs: uris,
		}

		err := req.Validate(defaultPolicy)

		Expect(err).To(HaveOccurred())
		oauthErr, ok := oauth.AsOAuthError(err)
		Expect(ok).To(BeTrue())
		Expect(oauthErr.Code).To(Equal(oauth.ErrorCodeInvalidRedirectURI))
	})

	It("should deduplicate redirect_uris before checking count", func() {
		uris := make([]string, 0, oauth.MaxDCRRedirectURICount+2)
		for i := 0; i < oauth.MaxDCRRedirectURICount; i++ {
			uris = append(uris, fmt.Sprintf("http://127.0.0.1:%d/cb", 8000+i))
		}
		// Duplicates push raw length past MaxDCRRedirectURICount, but distinct count is within limit.
		uris = append(uris, uris[0], uris[1])

		req := ClientRegistrationRequest{
			ClientName:   "My App",
			RedirectURIs: uris,
		}

		err := req.Validate(defaultPolicy)

		Expect(err).NotTo(HaveOccurred())
		Expect(req.RedirectURIs).To(HaveLen(oauth.MaxDCRRedirectURICount))
	})

	It("should pass with valid input", func() {
		req := ClientRegistrationRequest{
			ClientName:   "My App",
			RedirectURIs: []string{"http://127.0.0.1:8080/cb"},
			GrantTypes:   []string{oauth.GrantTypeAuthorizationCode},
			LogoURI:      "https://example.com/logo.png",
		}

		err := req.Validate(defaultPolicy)

		Expect(err).NotTo(HaveOccurred())
	})
})
