// Copyright (c) Tencent. Licensed under the MIT License.

package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"

	"github.com/gin-gonic/gin"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"bkauth/pkg/oauth"
	"bkauth/pkg/service/types"
	"bkauth/pkg/util"
)

var _ = Describe("Client credentials", func() {
	single := types.App{TenantMode: util.TenantModeSingle, TenantID: "tenant-a"}
	global := types.App{TenantMode: util.TenantModeGlobal}
	DescribeTable("resolves the tenant without using a user session",
		func(multi bool, app types.App, headers []string, want string) {
			tenant, err := clientCredentialsTenant(multi, app, headers)
			Expect(tenant).To(Equal(want))
			if want == "" {
				Expect(err).NotTo(BeNil())
				Expect(err.Code).To(Equal(oauth.ErrorCodeInvalidRequest))
			} else {
				Expect(err).To(BeNil())
			}
		},
		Entry("single-tenant deployment", false, single, []string{"ignored"}, "default"),
		Entry("app tenant", true, single, nil, "tenant-a"),
		Entry("explicit match", true, single, []string{"tenant-a"}, "tenant-a"),
		Entry("mismatch", true, single, []string{"tenant-b"}, ""),
		Entry("empty header", true, single, []string{""}, ""),
		Entry("global app", true, global, []string{"tenant-b"}, "tenant-b"),
		Entry("missing", true, global, nil, ""),
		Entry("invalid", true, global, []string{"Bad!"}, ""),
		Entry("ambiguous", true, global, []string{"tenant-a", "tenant-b"}, ""),
		Entry("unknown mode", true, types.App{}, []string{"tenant-a"}, ""),
	)

	DescribeTable("resolves resource parameters without requiring a second client ID in the body",
		func(realm, params string, want []string) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/token",
				strings.NewReader("grant_type=client_credentials"+params))
			c.Request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			var req TokenRequest
			Expect(c.ShouldBind(&req)).To(Succeed())
			Expect(req.GrantType).To(Equal(oauth.GrantTypeClientCredentials))
			aud, err := clientCredentialsAudience(context.Background(), realm, req.Resources)
			if want == nil {
				Expect(err).NotTo(BeNil())
				Expect(err.Code).To(Equal(oauth.ErrorCodeInvalidTarget))
				Expect(aud).To(BeEmpty())
				return
			}
			Expect(err).To(BeNil())
			Expect(aud).To(Equal(want))
		},
		Entry("omitted", "blueking", "", []string{"mcp:*", "gateway:*/api:*"}),
		Entry("repeated", "blueking", "&resource=mcp:alpha&resource=mcp:beta&resource=mcp:alpha",
			[]string{"mcp:alpha", "mcp:beta"}),
		Entry("empty", "blueking", "&resource=", nil),
		Entry("blank", "blueking", "&resource=++", nil),
		Entry("wrong realm", "blueking", "&resource=service:test", nil),
		Entry("no service wildcard", "bk-devops", "", nil),
		Entry("specific service", "bk-devops", "&resource=service:codecc", []string{"service:codecc"}),
		Entry("fixed resource is not a wildcard", "bk-gpu", "", nil),
		Entry("explicit fixed resource", "bk-gpu", "&resource=resource:all", []string{"resource:all"}),
	)
})
