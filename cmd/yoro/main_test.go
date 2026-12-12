package main

import (
	"testing"

	"github.com/zackb/yoro/internal/config"
)

// TestResolvePlainIcons checks the flag/env/config OR: any source enables
// plain icons, and the default is the nerd set.
func TestResolvePlainIcons(t *testing.T) {
	t.Setenv("YORO_PLAIN_ICONS", "")
	if resolvePlainIcons(false, config.Config{}) {
		t.Error("default should be nerd icons")
	}
	if !resolvePlainIcons(true, config.Config{}) {
		t.Error("flag should enable plain icons")
	}
	if !resolvePlainIcons(false, config.Config{PlainIcons: true}) {
		t.Error("config should enable plain icons")
	}
	t.Setenv("YORO_PLAIN_ICONS", "1")
	if !resolvePlainIcons(false, config.Config{}) {
		t.Error("env should enable plain icons")
	}
}
