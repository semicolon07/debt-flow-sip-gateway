package capability

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strings"
	"time"
)

// StartProof authenticates the original acceptance time, even when relayed by
// an untrusted client. Use a domain-separated MAC key, never the AES key directly.
func (c *Codec) StartProof(token string, binding CallBinding, at time.Time) (string, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 5 || parts[0] != TokenVersion {
		return "", errors.New("invalid capability")
	}
	kid, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", err
	}
	key, ok := c.keys[string(kid)]
	if !ok {
		return "", errors.New("unknown key")
	}
	var claims CallClaims
	if err = c.open(token, &claims); err != nil {
		return "", err
	}
	if claims.Type != CallType || claims.GatewayID != c.gatewayID || claims.SessionID != binding.SessionID ||
		claims.UserSessionID != binding.UserSessionID || claims.CollectionID != binding.CollectionID ||
		claims.CollectionBindingID != binding.CollectionBindingID || claims.CallID != binding.CallID ||
		claims.CallContextID != binding.CallContextID || claims.DialCommandID != binding.CommandID || blank(binding.CommandID) {
		return "", errors.New("invalid receipt scope")
	}
	fields := []string{c.gatewayID, binding.CollectionID, binding.CollectionBindingID, binding.SessionID, binding.CallID, binding.CallContextID, binding.CommandID, at.UTC().Format(time.RFC3339Nano)}
	for _, field := range fields {
		if field == "" || strings.ContainsAny(field, "\r\n") {
			return "", errors.New("invalid receipt field")
		}
	}
	derive := hmac.New(sha256.New, key)
	derive.Write([]byte("debt-flow/gateway/start-receipt/v1"))
	derived := derive.Sum(nil)
	defer clear(derived)
	mac := hmac.New(sha256.New, derived)
	mac.Write([]byte(strings.Join(fields, "\n")))
	return parts[1] + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}
