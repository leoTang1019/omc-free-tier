package opencodezen

import (
	"encoding/json"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func TestTrimModelPrefixHandlesPluginAndAuthPrefixes(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"big-pickle", "big-pickle"},
		{"opencode-zen-free/big-pickle", "big-pickle"},
		{"auth/opencode-zen-free/big-pickle", "big-pickle"},
		{"auth/vendor/model", "vendor/model"},
		{"opencode-zen-free/vendor/model", "vendor/model"},
	} {
		if got := trimModelPrefix(tc.in); got != tc.want {
			t.Errorf("trimModelPrefix(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestPrepareRequestAcceptsQualifiedModelIDs(t *testing.T) {
	resetPluginState()
	sender := testDiscovery().sender()
	body, _ := json.Marshal(map[string]any{
		"model":    "auth/opencode-zen-free/big-pickle",
		"messages": []map[string]any{{"role": "user", "content": "hi"}},
	})
	plan, err := prepareRequest(pluginapi.ExecutorRequest{
		AuthID:      authFileName,
		Model:       "auth/opencode-zen-free/big-pickle",
		Payload:     body,
		StorageJSON: testCredential(),
	}, sender)
	if err != nil {
		t.Fatal(err)
	}
	var sent map[string]any
	if err := json.Unmarshal(plan.HTTP.Body, &sent); err != nil {
		t.Fatal(err)
	}
	if plan.Model.Key != "big-pickle" || sent["model"] != "big-pickle" {
		t.Fatalf("upstream model = %q body=%v", plan.Model.Key, sent["model"])
	}
}
