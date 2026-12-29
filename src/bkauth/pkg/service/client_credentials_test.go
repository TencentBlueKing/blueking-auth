// Copyright (c) Tencent. Licensed under the MIT License.

package service

import (
	"context"
	"errors"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jmoiron/sqlx"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"go.uber.org/mock/gomock"

	"bkauth/pkg/database"
	"bkauth/pkg/database/dao"
	"bkauth/pkg/database/dao/mock"
	"bkauth/pkg/oauth"
	"bkauth/pkg/service/types"
)

var _ = Describe("IssueTokenForClientCredentials", func() {
	var (
		svc    oauthTokenService
		access *mock.MockOAuthAccessTokenManager
		m      sqlmock.Sqlmock
	)
	ctx := context.Background()
	issue := func() (types.ApplicationAccessToken, error) {
		return svc.IssueTokenForClientCredentials(ctx, "blueking", "my-app", "tenant-a", []string{"mcp:test"}, 120)
	}
	BeforeEach(func() {
		ctl := gomock.NewController(GinkgoT())
		access = mock.NewMockOAuthAccessTokenManager(ctl)
		svc = oauthTokenService{
			accessTokenManager:  access,
			refreshTokenManager: mock.NewMockOAuthRefreshTokenManager(ctl),
		}
		db, dbMock := database.NewMockSqlxDB()
		m = dbMock
		DeferCleanup(m.ExpectationsWereMet)
		DeferCleanup(db.Close)
		DeferCleanup(useMockDefaultDB(db))
	})

	It("creates independent hashed access tokens with no refresh token or user", func() {
		var stored []dao.OAuthAccessToken
		access.EXPECT().CreateWithTx(ctx, gomock.Any(), gomock.Any()).DoAndReturn(
			func(_ context.Context, _ *sqlx.Tx, token dao.OAuthAccessToken) (int64, error) {
				stored = append(stored, token)
				return 1, nil
			}).Times(2)
		for i := range 2 {
			m.ExpectBegin()
			m.ExpectCommit()
			token, err := issue()
			Expect(err).NotTo(HaveOccurred())
			Expect(token.AccessToken).To(HavePrefix("bks_"))
			Expect(oauth.IsAcceptedTokenFormat(token.AccessToken)).To(BeTrue())
			Expect(token.ExpiresIn).To(Equal(int64(120)))
			at := stored[i]
			Expect(at.TokenHash).To(Equal(oauth.HashToken(token.AccessToken)))
			Expect(at.TokenMask).To(Equal(oauth.MaskToken(token.AccessToken)))
			Expect(at.ClientID).To(Equal("my-app"))
			Expect(at.Sub).To(Equal(at.ClientID))
			Expect(at.Username).To(BeEmpty())
			Expect(at.TenantID).To(Equal("tenant-a"))
			Expect(at.RealmName).To(Equal("blueking"))
			Expect(at.Audience).To(Equal(`["mcp:test"]`))
			Expect(at.ExpiresAt).To(BeTemporally("~", time.Now().Add(120*time.Second), time.Second))
			Expect(at.GrantID).NotTo(BeEmpty())
		}
		Expect(stored[0].GrantID).NotTo(Equal(stored[1].GrantID))
		Expect(stored[0].JTI).NotTo(Equal(stored[1].JTI))
		Expect(stored[0].TokenHash).NotTo(Equal(stored[1].TokenHash))
		m.ExpectClose()
	})

	It("does not return a token after an insert error", func() {
		m.ExpectBegin()
		m.ExpectRollback()
		m.ExpectClose()
		access.EXPECT().CreateWithTx(ctx, gomock.Any(), gomock.Any()).Return(int64(0), errors.New("insert"))
		token, err := issue()
		Expect(err).To(HaveOccurred())
		Expect(token).To(BeZero())
	})
})
