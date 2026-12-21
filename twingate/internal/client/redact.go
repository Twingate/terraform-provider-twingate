package client

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

const (
	redactedValue = "[REDACTED]"

	// maxLoggedBodySize caps how much of a (redacted) body is written to the log.
	maxLoggedBodySize = 4096
)

// sensitiveKeyParts are matched against JSON keys after lowercasing and removing
// "_" and "-", so "refresh_token", "refreshToken" and "Refresh-Token" all match.
// Matching on substrings errs on the side of masking too much: a key is masked
// if it contains any of these.
var sensitiveKeyParts = []string{ //nolint:gochecknoglobals
	"token",
	"secret",
	"password",
	"passwd",
	"key",
	"credential",
	"authorization",
	"cookie",
	"cert",
	// HTTP header collections (e.g. Web App requestHeaderRewrites) commonly
	// carry credentials such as Authorization values, so they are masked whole.
	"header",
}

var keyNormalizer = strings.NewReplacer("_", "", "-", "") //nolint:gochecknoglobals

func isSensitiveKey(key string) bool {
	normalized := strings.ToLower(keyNormalizer.Replace(key))

	for _, part := range sensitiveKeyParts {
		if strings.Contains(normalized, part) {
			return true
		}
	}

	return false
}

// keyValuePairName reports whether obj is a key/value pair such as
// {"key": "Authorization", "value": "..."} or {"name": "...", "value": "..."},
// and if so returns the pair's name field and its value.
func keyValuePairName(obj map[string]any) (string, string, bool) {
	if _, hasValue := obj["value"]; !hasValue {
		return "", "", false
	}

	for _, field := range []string{"key", "name"} {
		if name, ok := obj[field].(string); ok {
			return field, name, true
		}
	}

	return "", "", false
}

// redactValue returns a copy of a decoded JSON value with the value of every
// sensitive key replaced by redactedValue, at any depth. A sensitive key that
// holds an object or array is masked whole rather than walked, so a child with
// an unanticipated name (e.g. "pass" under "credentials") cannot leak.
//
// In a key/value pair the name field is kept, since it names the entry rather
// than holding a secret, and "value" is masked when that name is sensitive.
func redactValue(value any) any {
	switch val := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(val))
		nameField, pairName, isPair := keyValuePairName(val)

		for key, child := range val {
			if isPair && key == nameField {
				out[key] = child

				continue
			}

			if isSensitiveKey(key) || (isPair && key == "value" && isSensitiveKey(pairName)) {
				out[key] = redactedValue

				continue
			}

			out[key] = redactValue(child)
		}

		return out

	case []any:
		out := make([]any, len(val))
		for i, v := range val {
			out[i] = redactValue(v)
		}

		return out

	default:
		return value
	}
}

// redactBody makes an HTTP body safe to log. JSON bodies are logged with
// sensitive values masked. Anything that is not valid JSON is never logged
// verbatim, only its size, because it cannot be masked reliably.
// The result is truncated to maxLoggedBodySize.
func redactBody(body []byte) string {
	if len(bytes.TrimSpace(body)) == 0 {
		return "<empty>"
	}

	if !json.Valid(body) {
		return fmt.Sprintf("<non-JSON body, %d bytes>", len(body))
	}

	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()

	var decoded any
	if err := decoder.Decode(&decoded); err != nil {
		return fmt.Sprintf("<non-JSON body, %d bytes>", len(body))
	}

	var buf bytes.Buffer

	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)

	if err := encoder.Encode(redactValue(decoded)); err != nil {
		return fmt.Sprintf("<unloggable body, %d bytes>", len(body))
	}

	out := strings.TrimSuffix(buf.String(), "\n")
	if len(out) > maxLoggedBodySize {
		return fmt.Sprintf("%s... <truncated, %d bytes total>", out[:maxLoggedBodySize], len(out))
	}

	return out
}
