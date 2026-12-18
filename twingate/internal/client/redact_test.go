package client

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestIsSensitiveKey(t *testing.T) {
	for _, key := range []string{
		"token", "refresh_token", "refreshToken", "accessToken", "access_token",
		"Refresh-Token", "ACCESS_TOKEN", "apiKey", "api_key", "X-Api-Key",
		"password", "clientSecret", "privateKey", "credentials", "Authorization",
		"certificate", "cookie", "requestHeaderRewrites", "headers",
	} {
		assert.True(t, isSensitiveKey(key), "expected %q to be sensitive", key)
	}

	for _, key := range []string{
		"id", "name", "status", "error", "message", "query", "variables",
		"data", "connectorId", "remoteNetworkId", "address",
	} {
		assert.False(t, isSensitiveKey(key), "expected %q not to be sensitive", key)
	}
}

func TestRedactBody(t *testing.T) {
	cases := []struct {
		name     string
		body     string
		expected string
	}{
		{
			name:     "REST refresh_token",
			body:     `{"refresh_token":"secret-value"}`,
			expected: `{"refresh_token":"[REDACTED]"}`,
		},
		{
			name:     "GraphQL response with nested camelCase tokens",
			body:     `{"data":{"result":{"entity":{"id":"x","accessToken":"a-secret","refreshToken":"r-secret"},"ok":true}}}`,
			expected: `{"data":{"result":{"entity":{"accessToken":"[REDACTED]","id":"x","refreshToken":"[REDACTED]"},"ok":true}}}`,
		},
		{
			name:     "object under a sensitive-looking key is masked whole",
			body:     `{"data":{"connectorGenerateTokens":{"connectorTokens":{"accessToken":"a-secret","refreshToken":"r-secret"},"ok":true}}}`,
			expected: `{"data":{"connectorGenerateTokens":"[REDACTED]"}}`,
		},
		{
			name:     "service account key mutation is masked whole",
			body:     `{"data":{"serviceAccountKeyCreate":{"entity":{"id":"x"},"token":"t-secret","ok":true}}}`,
			expected: `{"data":{"serviceAccountKeyCreate":"[REDACTED]"}}`,
		},
		{
			name:     "GraphQL request variables",
			body:     `{"query":"mutation($id: ID!) { x }","variables":{"id":"abc","token":"t-secret"}}`,
			expected: `{"query":"mutation($id: ID!) { x }","variables":{"id":"abc","token":"[REDACTED]"}}`,
		},
		{
			name:     "sensitive key holding an object is masked whole",
			body:     `{"credentials":{"user":"u","pass":"p-secret"}}`,
			expected: `{"credentials":"[REDACTED]"}`,
		},
		{
			name:     "arrays are walked",
			body:     `[{"token":"t1-secret"},{"name":"keep","secret":"s-secret"}]`,
			expected: `[{"token":"[REDACTED]"},{"name":"keep","secret":"[REDACTED]"}]`,
		},
		{
			name:     "numbers keep their precision",
			body:     `{"count":12345678901234567890,"ratio":0.1}`,
			expected: `{"count":12345678901234567890,"ratio":0.1}`,
		},
		{
			name:     "HTML characters are not escaped",
			body:     `{"error":"a < b & c"}`,
			expected: `{"error":"a < b & c"}`,
		},
		{
			name:     "Web App header rewrites are masked whole",
			body:     `{"variables":{"name":"app","requestHeaderRewrites":[{"key":"Authorization","value":"Bearer secret-value"}]}}`,
			expected: `{"variables":{"name":"app","requestHeaderRewrites":"[REDACTED]"}}`,
		},
		{
			name:     "key/value pair with a sensitive name masks the value and keeps the name",
			body:     `{"items":[{"key":"Authorization","value":"Bearer secret-value"},{"name":"X-Api-Key","value":"k-secret"}]}`,
			expected: `{"items":[{"key":"Authorization","value":"[REDACTED]"},{"name":"X-Api-Key","value":"[REDACTED]"}]}`,
		},
		{
			name:     "key/value pair with a harmless name is kept",
			body:     `{"tags":[{"key":"env","value":"prod"}]}`,
			expected: `{"tags":[{"key":"env","value":"prod"}]}`,
		},
		{
			name:     "trailing closing brace is treated as non-JSON",
			body:     `{"status":429}}`,
			expected: `<non-JSON body, 15 bytes>`,
		},
		{
			name:     "trailing closing bracket is treated as non-JSON",
			body:     `"secret-value"]`,
			expected: `<non-JSON body, 15 bytes>`,
		},
		{
			name:     "concatenated JSON values are treated as non-JSON",
			body:     `{"a":1}{"refresh_token":"secret-value"}`,
			expected: `<non-JSON body, 39 bytes>`,
		},
		// Formats below mirror what the controller returns.
		{
			name:     "REST validate_tokens success",
			body:     `{"status":200}`,
			expected: `{"status":200}`,
		},
		{
			name:     "REST connector refresh response",
			body:     `{"status":200,"data":{"access_token":"a-secret","refresh_token":"r-secret"}}`,
			expected: `{"data":{"access_token":"[REDACTED]","refresh_token":"[REDACTED]"},"status":200}`,
		},
		{
			name:     "REST throttled error is kept for debugging",
			body:     `{"status":429,"error":"Request was throttled. Expected available in 5 seconds.","code":"throttled"}`,
			expected: `{"code":"throttled","error":"Request was throttled. Expected available in 5 seconds.","status":429}`,
		},
		{
			name:     "REST invalid refresh token error is kept for debugging",
			body:     `{"status":410,"error":"Invalid refresh token.","code":"access_node_invalid_refresh_token"}`,
			expected: `{"code":"access_node_invalid_refresh_token","error":"Invalid refresh token.","status":410}`,
		},
		{
			name:     "GraphQL throttled error is kept for debugging",
			body:     `{"data":{"status":429,"error":"Request was throttled. Expected available in 5 seconds."},"status":429}`,
			expected: `{"data":{"error":"Request was throttled. Expected available in 5 seconds.","status":429},"status":429}`,
		},
		{
			name:     "non-sensitive body is unchanged",
			body:     `{"error":"rate limited"}`,
			expected: `{"error":"rate limited"}`,
		},
		{
			name:     "JSON string scalar",
			body:     `"hello"`,
			expected: `"hello"`,
		},
		{
			name:     "non-JSON body is never logged verbatim",
			body:     `<html>refresh_token=secret-value</html>`,
			expected: `<non-JSON body, 39 bytes>`,
		},
		{
			name:     "truncated JSON is treated as non-JSON",
			body:     `{"refresh_token":"secret-va`,
			expected: `<non-JSON body, 27 bytes>`,
		},
		{
			name:     "trailing data after JSON is treated as non-JSON",
			body:     `{"a":1} refresh_token=secret-value`,
			expected: `<non-JSON body, 34 bytes>`,
		},
		{
			name:     "empty body",
			body:     ``,
			expected: `<empty>`,
		},
		{
			name:     "whitespace-only body",
			body:     "  \n",
			expected: `<empty>`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.expected, redactBody([]byte(tc.body)))
		})
	}
}

func TestRedactBody_Truncates(t *testing.T) {
	body := `{"message":"` + strings.Repeat("x", 2*maxLoggedBodySize) + `"}`

	out := redactBody([]byte(body))

	assert.True(t, strings.HasPrefix(out, `{"message":"xxx`))
	assert.Contains(t, out, "... <truncated, ")
	assert.Less(t, len(out), maxLoggedBodySize+100)
}
