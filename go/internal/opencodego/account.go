package opencodego

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
)

// APIKeyAccount is a validated API-key credential ready to be saved as an auth file.
type APIKeyAccount struct {
	JSON  []byte
	Name  string
	Label string
}

func validAPIKey(key string) bool {
	if len(key) < 4 || len(key) > 512 {
		return false
	}
	for _, r := range key {
		if r <= 0x20 || r >= 0x7f {
			return false
		}
	}
	return true
}

func validLabel(label string) bool {
	if len(label) > 128 {
		return false
	}
	for _, r := range label {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

// BuildAPIKeyAccount turns a directly entered OpenCode Go API key into the
// private auth-file record CPA persists. Repeated submissions of the same key
// map to one file name so they update that credential instead of duplicating it.
func BuildAPIKeyAccount(apiKey, label string) (APIKeyAccount, error) {
	key := strings.TrimSpace(apiKey)
	label = strings.TrimSpace(label)
	if !validAPIKey(key) || !validLabel(label) {
		return APIKeyAccount{}, errors.New("invalid OpenCode Go API key")
	}
	c := credential{Type: credentialProvider, APIKey: key, Label: label}
	raw, err := json.Marshal(c)
	if err != nil {
		return APIKeyAccount{}, errors.New("invalid OpenCode Go API key")
	}
	sum := sha256.Sum256([]byte(key))
	return APIKeyAccount{
		JSON:  raw,
		Name:  "opencode-go-" + hex.EncodeToString(sum[:4]) + ".json",
		Label: c.label(),
	}, nil
}
