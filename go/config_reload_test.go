package main

import (
	"reflect"
	"testing"

	"github.com/leoTang1019/omc-free-tier/internal/opencodego"
)

func TestRejectedReloadKeepsProviderConfiguration(t *testing.T) {
	t.Cleanup(func() {
		if err := configure(nil); err != nil {
			t.Error(err)
		}
	})
	if err := configure([]byte("opencode_go:\n  exclude_models: [original-go-model]\nsensenova:\n  max_concurrency: 3\n")); err != nil {
		t.Fatal(err)
	}
	beforeSenseNova := getSenseNovaConfig()
	beforeGo := opencodego.ExcludedModels()
	reload := []byte("opencode_go:\n  exclude_models: [new-go-model]\nsensenova:\n  max_concurrency: 4\nminimax_code:\n  region: invalid\n")
	if err := configure(reload); err == nil {
		t.Fatal("invalid MiniMax Code region was accepted")
	}
	if got := opencodego.ExcludedModels(); !reflect.DeepEqual(got, beforeGo) {
		t.Errorf("OpenCode Go settings changed from %v to %v", beforeGo, got)
	}
	if got := getSenseNovaConfig(); !reflect.DeepEqual(got, beforeSenseNova) {
		t.Errorf("SenseNova settings changed from %+v to %+v", beforeSenseNova, got)
	}
}
