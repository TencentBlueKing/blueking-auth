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

package util

import (
	"encoding/base64"
	"encoding/json"
	"strings"
)

// PeekUnverifiedJWTIssuer returns the iss claim of raw if raw has the shape of a
// signed compact JWS (RFC 7515 §7.1): three non-empty base64url segments whose
// header names a real alg and whose payload carries a string iss.
//
// The signature is NOT verified, so the issuer is a routing hint only: it may
// decide where a token is sent, never what the token is trusted for. A forged
// iss merely routes a token to a verifier that rejects it.
//
// Unsecured JWTs (alg "none", RFC 7519 §6) and JWEs (five segments) are
// rejected: neither is a bearer access token anyone should be forwarding.
//
// Cost: this is base64url and JSON decoding, with no cryptography, linear in
// len(raw), so callers bound the length before calling. Measured on an AMD EPYC
// 7K62 (see the benchmarks in jwt_test.go): about 4µs for a typical 1 KB RS256
// token, about 16µs at 8 KB, and about 150ns for input without '.', which
// returns before anything is decoded. That is well under the Redis round trip
// that follows, so no cheaper pre-filter is needed. In particular there is no
// "eyJ" prefix check: "eyJ" only encodes a header starting with `{"`, and JSON
// allows whitespace there, so such a check would reject valid JWTs to save time
// that is not being spent.
func PeekUnverifiedJWTIssuer(raw string) (string, bool) {
	header, rest, ok := strings.Cut(raw, ".")
	if !ok {
		return "", false
	}
	payload, signature, ok := strings.Cut(rest, ".")
	if !ok || signature == "" || strings.Contains(signature, ".") {
		return "", false
	}
	if _, err := base64.RawURLEncoding.DecodeString(signature); err != nil {
		return "", false
	}

	var h struct {
		Alg string `json:"alg"`
	}
	if !decodeJWTSegment(header, &h) || h.Alg == "" || strings.EqualFold(h.Alg, "none") {
		return "", false
	}

	var claims struct {
		Iss string `json:"iss"`
	}
	if !decodeJWTSegment(payload, &claims) || claims.Iss == "" {
		return "", false
	}
	return claims.Iss, true
}

// decodeJWTSegment decodes one base64url (unpadded, RFC 7515 §2) segment holding
// a JSON object into v. A member of the wrong type, e.g. a numeric iss, fails
// the decode rather than reading as empty.
func decodeJWTSegment(segment string, v any) bool {
	if segment == "" {
		return false
	}
	data, err := base64.RawURLEncoding.DecodeString(segment)
	if err != nil {
		return false
	}
	return json.Unmarshal(data, v) == nil
}
