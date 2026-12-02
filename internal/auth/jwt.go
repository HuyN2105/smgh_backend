//
// Created by HuyN on 2026/10/17.
// Description: Định nghĩa cấu trúc DeviceClaims và TokenValidator thực hiện kiểm tra chữ ký HMAC-SHA256,
// thời hạn token (exp) và trích xuất định danh thiết bị không trạng thái (stateless JWT).
//

package auth

import (
	"crypto/rand"
	"errors"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

type DeviceClaims struct {
	DeviceID string `json:"device_id"`
	jwt.RegisteredClaims
}

type TokenValidator struct {
	secret []byte
}

func NewTokenValidator(secret []byte) *TokenValidator {
	return &TokenValidator{secret: secret}
}

func (tv *TokenValidator) ParseAndValidate(tokenStr string) (*DeviceClaims, error) {
	tokenStr = strings.TrimSpace(tokenStr)
	tokenStr = strings.TrimSpace(strings.TrimPrefix(tokenStr, "Bearer "))
	if tokenStr == "" {
		return nil, errors.New("missing_token")
	}

	claims := &DeviceClaims{}
	token, err := jwt.ParseWithClaims(tokenStr, claims, func(*jwt.Token) (any, error) {
		return tv.secret, nil
	}, jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}), jwt.WithExpirationRequired())
	switch {
	case errors.Is(err, jwt.ErrTokenMalformed):
		return nil, errors.New("malformed_token")
	case errors.Is(err, jwt.ErrTokenSignatureInvalid), errors.Is(err, jwt.ErrTokenUnverifiable):
		return nil, errors.New("invalid_signature_or_algorithm")
	case errors.Is(err, jwt.ErrTokenExpired):
		return nil, errors.New("expired_token")
	case errors.Is(err, jwt.ErrTokenRequiredClaimMissing):
		return nil, errors.New("missing_expiration")
	case errors.Is(err, jwt.ErrTokenNotValidYet):
		return nil, errors.New("token_not_valid_yet")
	case err != nil || !token.Valid:
		return nil, errors.New("invalid_token")
	case strings.TrimSpace(claims.DeviceID) == "":
		return nil, errors.New("missing_device_id")
	}

	return claims, nil
}

func (tv *TokenValidator) IssueDeviceToken(deviceID string) (string, error) {
	now := time.Now()
	claims := DeviceClaims{
		DeviceID: deviceID,
		RegisteredClaims: jwt.RegisteredClaims{
			ID:        rand.Text(),
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(365 * 24 * time.Hour)),
		},
	}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(tv.secret)
}
