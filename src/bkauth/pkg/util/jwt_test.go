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

package util_test

import (
	"encoding/base64"
	"strings"
	"testing"

	. "github.com/onsi/ginkgo/v2"
	"github.com/stretchr/testify/assert"

	"bkauth/pkg/util"
)

func jwtSegment(s string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(s))
}

func buildJWT(header, payload, signature string) string {
	return jwtSegment(header) + "." + jwtSegment(payload) + "." + signature
}

var _ = Describe("PeekUnverifiedJWTIssuer", func() {
	const (
		header    = `{"alg":"RS256","typ":"at+jwt"}`
		payload   = `{"iss":"https://idp.example.com","sub":"u1"}`
		signature = "c2lnbmF0dXJl"
	)

	It("returns the issuer of a signed JWT", func() {
		iss, ok := util.PeekUnverifiedJWTIssuer(buildJWT(header, payload, signature))

		assert.True(GinkgoT(), ok)
		assert.Equal(GinkgoT(), "https://idp.example.com", iss)
	})

	It("accepts a header with leading whitespace, whose encoding does not start with eyJ", func() {
		raw := buildJWT(` {"alg":"ES256"}`, payload, signature)

		iss, ok := util.PeekUnverifiedJWTIssuer(raw)

		assert.True(GinkgoT(), ok)
		assert.Equal(GinkgoT(), "https://idp.example.com", iss)
	})

	DescribeTable("rejects anything that is not a signed JWT with an issuer",
		func(raw string) {
			iss, ok := util.PeekUnverifiedJWTIssuer(raw)

			assert.False(GinkgoT(), ok)
			assert.Empty(GinkgoT(), iss)
		},
		Entry("empty", ""),
		Entry("opaque token", "demo_pat_abc"),
		Entry("one separator", jwtSegment(header)+"."+jwtSegment(payload)),
		Entry("empty signature", buildJWT(header, payload, "")),
		Entry("four segments", buildJWT(header, payload, signature)+"."+signature),
		Entry("five segments (JWE)", buildJWT(header, payload, signature)+"."+signature+"."+signature),
		Entry("empty header", "."+jwtSegment(payload)+"."+signature),
		Entry("empty payload", jwtSegment(header)+".."+signature),
		Entry("padded segment", jwtSegment(header)+"="+"."+jwtSegment(payload)+"."+signature),
		Entry("standard base64 signature", buildJWT(header, payload, "a+b/")),
		Entry("header not JSON", buildJWT("not json", payload, signature)),
		Entry("header a JSON array", buildJWT(`["alg"]`, payload, signature)),
		Entry("header null", buildJWT(`null`, payload, signature)),
		Entry("no alg", buildJWT(`{"typ":"JWT"}`, payload, signature)),
		Entry("alg none", buildJWT(`{"alg":"none"}`, payload, signature)),
		Entry("alg None", buildJWT(`{"alg":"None"}`, payload, signature)),
		Entry("payload not JSON", buildJWT(header, "not json", signature)),
		Entry("no iss", buildJWT(header, `{"sub":"u1"}`, signature)),
		Entry("empty iss", buildJWT(header, `{"iss":""}`, signature)),
		Entry("numeric iss", buildJWT(header, `{"iss":42}`, signature)),
		Entry("array iss", buildJWT(header, `{"iss":["https://idp.example.com"]}`, signature)),
	)
})

func benchmarkPeekUnverifiedJWTIssuer(b *testing.B, raw string) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_, _ = util.PeekUnverifiedJWTIssuer(raw)
	}
}

// A typical RS256 access token: a ~1 KB JWT with a 256-byte signature.
func BenchmarkPeekUnverifiedJWTIssuerTypical(b *testing.B) {
	payload := `{"iss":"https://idp.example.com","sub":"u1","aud":["api"],"scope":"` + strings.Repeat("s", 400) + `"}`
	benchmarkPeekUnverifiedJWTIssuer(b, buildJWT(`{"alg":"RS256","typ":"at+jwt","kid":"k1"}`, payload,
		jwtSegment(strings.Repeat("x", 256))))
}

// The worst case allowed through: a JWT at the default maxJWTLength of 8 KB.
func BenchmarkPeekUnverifiedJWTIssuerMaxLength(b *testing.B) {
	payload := `{"iss":"https://idp.example.com","pad":"` + strings.Repeat("p", 5600) + `"}`
	benchmarkPeekUnverifiedJWTIssuer(b, buildJWT(`{"alg":"RS256"}`, payload, jwtSegment(strings.Repeat("x", 256))))
}

// Garbage with no '.' is turned away before anything is decoded.
func BenchmarkPeekUnverifiedJWTIssuerNoSeparator(b *testing.B) {
	benchmarkPeekUnverifiedJWTIssuer(b, strings.Repeat("x", 8000))
}
