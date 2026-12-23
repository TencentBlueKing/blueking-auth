package blueking

import (
	"context"
	"errors"

	. "github.com/onsi/ginkgo/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"bkauth/pkg/external/bkapigateway"
	"bkauth/pkg/external/bkapigateway/mock"
	"bkauth/pkg/oauth"
)

var _ = Describe("bluekingRealm", func() {
	var r oauth.Realm
	BeforeEach(func() {
		r = New()
	})
	ctx := context.Background()

	Describe("Name", func() {
		It("should return correct value", func() {
			assert.Equal(GinkgoT(), "blueking", r.Name())
		})
	})

	Describe("IsWildcardAudience", func() {
		DescribeTable("cases",
			func(aud string, want bool) {
				assert.Equal(GinkgoT(), want, r.IsWildcardAudience(aud))
			},
			Entry("all MCP servers", "mcp:*", true),
			Entry("all APIs of one gateway", "gateway:gw/api:*", true),
			Entry("all APIs of all gateways", "gateway:*/api:*", true),
			Entry("concrete MCP server", "mcp:s1", false),
			Entry("concrete gateway API", "gateway:gw/api:get_host", false),
			Entry("unrecognized audience", "unknown:foo", false),
		)
	})

	Describe("ExtractAudiences", func() {
		DescribeTable("should reject invalid resources",
			func(resources []string) {
				_, err := r.ExtractAudiences(ctx, resources)
				assert.Error(GinkgoT(), err)
			},
			Entry("empty input", nil),
			Entry("unknown prefix", []string{"unknown:foo"}),
			Entry("gateway without API segment", []string{"gateway:gw"}),
			Entry("legacy colon-separated API segment", []string{"gateway:gw:api:get_host"}),
			Entry("wildcard gateway with concrete API", []string{"gateway:*/api:get_host"}),
		)

		It("should extract MCP audiences", func() {
			aud, err := r.ExtractAudiences(ctx, []string{"mcp:s1", "mcp:s2"})
			require.NoError(GinkgoT(), err)
			assert.Equal(GinkgoT(), []string{"mcp:s1", "mcp:s2"}, aud)
		})

		It("should keep the api segment in gateway audiences", func() {
			aud, err := r.ExtractAudiences(ctx,
				[]string{"gateway:gw/api:a1", "gateway:gw/api:a2", "gateway:gw/api:*"},
			)
			require.NoError(GinkgoT(), err)
			assert.Equal(GinkgoT(),
				[]string{"gateway:gw/api:a1", "gateway:gw/api:a2", "gateway:gw/api:*"}, aud)
		})

		It("should dedup identical gateway audiences", func() {
			aud, err := r.ExtractAudiences(ctx, []string{"gateway:gw/api:a1", "gateway:gw/api:a1"})
			require.NoError(GinkgoT(), err)
			assert.Equal(GinkgoT(), []string{"gateway:gw/api:a1"}, aud)
		})

		It("should not let a gateway wildcard absorb its specific apis", func() {
			aud, err := r.ExtractAudiences(ctx, []string{"gateway:gw/api:*", "gateway:gw/api:a1"})
			require.NoError(GinkgoT(), err)
			assert.Equal(GinkgoT(), []string{"gateway:gw/api:*", "gateway:gw/api:a1"}, aud)
		})

		It("should handle mixed types", func() {
			aud, err := r.ExtractAudiences(ctx,
				[]string{"mcp:s1", "gateway:gw1/api:*", "mcp:s2", "gateway:gw2/api:a1"},
			)
			require.NoError(GinkgoT(), err)
			assert.Equal(GinkgoT(),
				[]string{"mcp:s1", "gateway:gw1/api:*", "mcp:s2", "gateway:gw2/api:a1"}, aud)
		})

		It("should extract the global wildcards verbatim", func() {
			aud, err := r.ExtractAudiences(ctx, []string{"mcp:*", "gateway:*/api:*"})
			require.NoError(GinkgoT(), err)
			assert.Equal(GinkgoT(), []string{"mcp:*", "gateway:*/api:*"}, aud)
		})

		It("should handle URL format", func() {
			aud, err := r.ExtractAudiences(ctx,
				[]string{"https://bk.example.com/mcp-servers/my-server/sse"},
			)
			require.NoError(GinkgoT(), err)
			assert.Equal(GinkgoT(), []string{"mcp:my-server"}, aud)
		})
	})

	Describe("ResolveResourceDisplay", func() {
		// Isolate parsing/grouping specs from global bkapigateway state so they
		// never issue real HTTP calls even if bkapigateway.Init ran elsewhere.
		BeforeEach(func() {
			r = &bluekingRealm{}
		})

		It("should parse a single MCP resource", func() {
			display, err := r.ResolveResourceDisplay(ctx, "", []string{"mcp:bk-cmdb-mcp-server"})
			require.NoError(GinkgoT(), err)
			groups := display.([]ResourceGroup)
			require.Len(GinkgoT(), groups, 1)
			assert.Equal(GinkgoT(), "mcp", groups[0].Type)
			assert.Equal(GinkgoT(), "网关 MCP Server", groups[0].DisplayName)
			require.Len(GinkgoT(), groups[0].Items, 1)
			assert.Equal(GinkgoT(), "bk-cmdb-mcp-server", groups[0].Items[0].Name)
		})

		It("should parse multiple MCP resources into one group", func() {
			display, err := r.ResolveResourceDisplay(ctx, "", []string{"mcp:s1", "mcp:s2", "mcp:s3"})
			require.NoError(GinkgoT(), err)
			groups := display.([]ResourceGroup)
			require.Len(GinkgoT(), groups, 1)
			assert.Len(GinkgoT(), groups[0].Items, 3)
		})

		It("should parse gateway with wildcard API", func() {
			display, err := r.ResolveResourceDisplay(ctx, "", []string{"gateway:bk-apigateway-a/api:*"})
			require.NoError(GinkgoT(), err)
			groups := display.([]ResourceGroup)
			require.Len(GinkgoT(), groups, 1)
			assert.Equal(GinkgoT(), "api", groups[0].Type)
			require.Len(GinkgoT(), groups[0].Items, 1)
			item := groups[0].Items[0]
			assert.Equal(GinkgoT(), "bk-apigateway-a", item.Name)
			require.Len(GinkgoT(), item.Items, 1)
			assert.Equal(GinkgoT(), "*", item.Items[0].Name)
			assert.Equal(GinkgoT(), "所有 API", item.Items[0].DisplayName)
		})

		It("should parse gateway with specific APIs", func() {
			display, err := r.ResolveResourceDisplay(ctx, "",
				[]string{"gateway:gw1/api:get_host", "gateway:gw1/api:get_app"},
			)
			require.NoError(GinkgoT(), err)
			groups := display.([]ResourceGroup)
			require.Len(GinkgoT(), groups, 1)
			require.Len(GinkgoT(), groups[0].Items, 1)
			item := groups[0].Items[0]
			assert.Equal(GinkgoT(), "gw1", item.Name)
			require.Len(GinkgoT(), item.Items, 2)
		})

		It("should let wildcard override specific APIs", func() {
			display, err := r.ResolveResourceDisplay(ctx, "",
				[]string{"gateway:gw1/api:get_host", "gateway:gw1/api:*", "gateway:gw1/api:get_app"},
			)
			require.NoError(GinkgoT(), err)
			groups := display.([]ResourceGroup)
			item := groups[0].Items[0]
			require.Len(GinkgoT(), item.Items, 1)
			assert.Equal(GinkgoT(), "*", item.Items[0].Name)
		})

		It("should handle mixed MCP and gateway types", func() {
			display, err := r.ResolveResourceDisplay(ctx, "",
				[]string{"mcp:s1", "gateway:gw1/api:*", "mcp:s2", "gateway:gw2/api:a1", "gateway:gw2/api:a2"},
			)
			require.NoError(GinkgoT(), err)
			groups := display.([]ResourceGroup)
			require.Len(GinkgoT(), groups, 2)
			assert.Equal(GinkgoT(), "mcp", groups[0].Type)
			assert.Len(GinkgoT(), groups[0].Items, 2)
			assert.Equal(GinkgoT(), "api", groups[1].Type)
			assert.Len(GinkgoT(), groups[1].Items, 2)
		})

		It("should parse URL format", func() {
			display, err := r.ResolveResourceDisplay(ctx, "",
				[]string{"https://bk.example.com/mcp-servers/bk-cmdb-mcp-server/sse"},
			)
			require.NoError(GinkgoT(), err)
			groups := display.([]ResourceGroup)
			require.Len(GinkgoT(), groups, 1)
			assert.Equal(GinkgoT(), "bk-cmdb-mcp-server", groups[0].Items[0].Name)
		})

		It("should dedup duplicate gateway APIs within same gateway", func() {
			display, err := r.ResolveResourceDisplay(ctx, "", []string{"gateway:gw/api:a1", "gateway:gw/api:a1"})
			require.NoError(GinkgoT(), err)
			groups := display.([]ResourceGroup)
			assert.Len(GinkgoT(), groups[0].Items[0].Items, 1)
		})

		It("should error on empty input", func() {
			_, err := r.ResolveResourceDisplay(ctx, "", nil)
			assert.Error(GinkgoT(), err)
		})

		It("should error on empty name after prefix", func() {
			_, err := r.ResolveResourceDisplay(ctx, "", []string{"mcp:"})
			assert.Error(GinkgoT(), err)
		})
	})

	Describe("ResolveResourceDisplay with LookupClient", func() {
		var (
			ctl         *gomock.Controller
			mockClient  *mock.MockLookupClient
			realm       *bluekingRealm
			builtFor    string
			lookupCalls int
		)

		BeforeEach(func() {
			ctl = gomock.NewController(GinkgoT())
			mockClient = mock.NewMockLookupClient(ctl)
			builtFor = ""
			lookupCalls = 0
			realm = &bluekingRealm{
				newLookupClient: func(tenantID string) bkapigateway.LookupClient {
					builtFor = tenantID
					lookupCalls++
					return mockClient
				},
			}
		})

		AfterEach(func() {
			ctl.Finish()
		})

		It("should pass tenantID to LookupClient and use Title as DisplayName", func() {
			mockClient.EXPECT().LookupMCPServer(gomock.Any(), []string{"bk-cmdb"}).Return(
				map[string]bkapigateway.MCPServer{
					"bk-cmdb": {
						Name:                        "bk-cmdb",
						Title:                       "CMDB MCP Server",
						IsPublic:                    false,
						OAuth2PersonalClientEnabled: false,
					},
				}, nil,
			)

			display, err := realm.ResolveResourceDisplay(ctx, "tenant-a", []string{"mcp:bk-cmdb"})
			require.NoError(GinkgoT(), err)
			assert.Equal(GinkgoT(), 1, lookupCalls)
			assert.Equal(GinkgoT(), "tenant-a", builtFor)
			groups := display.([]ResourceGroup)
			require.Len(GinkgoT(), groups, 1)
			assert.Equal(GinkgoT(), "bk-cmdb", groups[0].Items[0].Name)
			assert.Equal(GinkgoT(), "CMDB MCP Server", groups[0].Items[0].DisplayName)
		})

		It("should batch query multiple MCP names", func() {
			mockClient.EXPECT().LookupMCPServer(gomock.Any(), []string{"s1", "s2"}).Return(
				map[string]bkapigateway.MCPServer{
					"s1": {Name: "s1", Title: "Server One"},
					"s2": {Name: "s2", Title: "Server Two"},
				}, nil,
			)

			display, err := realm.ResolveResourceDisplay(ctx, "tenant-a", []string{"mcp:s1", "mcp:s2"})
			require.NoError(GinkgoT(), err)
			assert.Equal(GinkgoT(), 1, lookupCalls)
			assert.Equal(GinkgoT(), "tenant-a", builtFor)
			groups := display.([]ResourceGroup)
			require.Len(GinkgoT(), groups[0].Items, 2)
			assert.Equal(GinkgoT(), "Server One", groups[0].Items[0].DisplayName)
			assert.Equal(GinkgoT(), "Server Two", groups[0].Items[1].DisplayName)
		})

		It("should fall back to name when MCP server is not found or has empty title", func() {
			mockClient.EXPECT().LookupMCPServer(gomock.Any(), []string{"s1", "s2", "s3"}).Return(
				map[string]bkapigateway.MCPServer{
					"s1": {Name: "s1", Title: "Server One"},
					"s2": {Name: "s2", Title: ""},
				}, nil,
			)

			display, err := realm.ResolveResourceDisplay(ctx, "tenant-a", []string{"mcp:s1", "mcp:s2", "mcp:s3"})
			require.NoError(GinkgoT(), err)
			groups := display.([]ResourceGroup)
			require.Len(GinkgoT(), groups[0].Items, 3)
			assert.Equal(GinkgoT(), "Server One", groups[0].Items[0].DisplayName)
			assert.Equal(GinkgoT(), "s2", groups[0].Items[1].DisplayName)
			assert.Equal(GinkgoT(), "s3", groups[0].Items[2].DisplayName)
		})

		It("should fall back to name when LookupMCPServer returns error", func() {
			mockClient.EXPECT().LookupMCPServer(gomock.Any(), []string{"s1"}).Return(
				nil, errors.New("network error"),
			)

			display, err := realm.ResolveResourceDisplay(ctx, "tenant-a", []string{"mcp:s1"})
			require.NoError(GinkgoT(), err)
			assert.Equal(GinkgoT(), 1, lookupCalls)
			assert.Equal(GinkgoT(), "tenant-a", builtFor)
			groups := display.([]ResourceGroup)
			assert.Equal(GinkgoT(), "s1", groups[0].Items[0].DisplayName)
		})

		It("should dedup MCP names before querying", func() {
			mockClient.EXPECT().LookupMCPServer(gomock.Any(), []string{"s1"}).Return(
				map[string]bkapigateway.MCPServer{
					"s1": {Name: "s1", Title: "Server One"},
				}, nil,
			)

			display, err := realm.ResolveResourceDisplay(ctx, "tenant-a", []string{"mcp:s1", "mcp:s1"})
			require.NoError(GinkgoT(), err)
			groups := display.([]ResourceGroup)
			require.Len(GinkgoT(), groups[0].Items, 1)
			assert.Equal(GinkgoT(), "Server One", groups[0].Items[0].DisplayName)
		})

		It("should skip wildcard when querying upstream", func() {
			display, err := realm.ResolveResourceDisplay(ctx, "tenant-a", []string{"mcp:*"})
			require.NoError(GinkgoT(), err)
			assert.Zero(GinkgoT(), lookupCalls)
			groups := display.([]ResourceGroup)
			require.Len(GinkgoT(), groups, 1)
			require.Len(GinkgoT(), groups[0].Items, 1)
			assert.Equal(GinkgoT(), "*", groups[0].Items[0].Name)
			assert.Equal(GinkgoT(), "*", groups[0].Items[0].DisplayName)
		})

		It("should query only concrete names when wildcard is mixed with specific MCP servers", func() {
			mockClient.EXPECT().LookupMCPServer(gomock.Any(), []string{"s1"}).Return(
				map[string]bkapigateway.MCPServer{
					"s1": {Name: "s1", Title: "Server One"},
				}, nil,
			)

			display, err := realm.ResolveResourceDisplay(ctx, "tenant-a", []string{"mcp:*", "mcp:s1"})
			require.NoError(GinkgoT(), err)
			assert.Equal(GinkgoT(), 1, lookupCalls)
			assert.Equal(GinkgoT(), "tenant-a", builtFor)
			groups := display.([]ResourceGroup)
			require.Len(GinkgoT(), groups[0].Items, 2)
			assert.Equal(GinkgoT(), "*", groups[0].Items[0].DisplayName)
			assert.Equal(GinkgoT(), "Server One", groups[0].Items[1].DisplayName)
		})

		It("should not call LookupMCPServer when only gateway resources present", func() {
			display, err := realm.ResolveResourceDisplay(ctx, "tenant-a", []string{"gateway:gw/api:*"})
			require.NoError(GinkgoT(), err)
			assert.Zero(GinkgoT(), lookupCalls)
			groups := display.([]ResourceGroup)
			require.Len(GinkgoT(), groups, 1)
			assert.Equal(GinkgoT(), "api", groups[0].Type)
		})

		It("should fall back to name when built without a lookup client", func() {
			bare := &bluekingRealm{}
			display, err := bare.ResolveResourceDisplay(ctx, "tenant-a", []string{"mcp:s1"})
			require.NoError(GinkgoT(), err)
			groups := display.([]ResourceGroup)
			require.Len(GinkgoT(), groups, 1)
			assert.Equal(GinkgoT(), "s1", groups[0].Items[0].DisplayName)
		})

		It("should handle mixed MCP and gateway with title resolution", func() {
			mockClient.EXPECT().LookupMCPServer(gomock.Any(), []string{"s1"}).Return(
				map[string]bkapigateway.MCPServer{
					"s1": {Name: "s1", Title: "Server One"},
				}, nil,
			)

			display, err := realm.ResolveResourceDisplay(ctx, "tenant-a",
				[]string{"mcp:s1", "gateway:gw/api:get_host"})
			require.NoError(GinkgoT(), err)
			assert.Equal(GinkgoT(), 1, lookupCalls)
			assert.Equal(GinkgoT(), "tenant-a", builtFor)
			groups := display.([]ResourceGroup)
			require.Len(GinkgoT(), groups, 2)
			assert.Equal(GinkgoT(), "Server One", groups[0].Items[0].DisplayName)
			assert.Equal(GinkgoT(), "gw", groups[1].Items[0].Name)
		})
	})
})
