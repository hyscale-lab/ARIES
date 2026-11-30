package openclaw

import (
	"strings"
	"testing"
)

func TestImageInstallsPinnedProviderPlugins(t *testing.T) {
	base := "ghcr.io/openclaw/openclaw:2026.7.1"
	if image, err := Image(base, nil); err != nil || image != base {
		t.Fatalf("Image without plugins = %q, %v", image, err)
	}
	plugins := []string{"@openclaw/deepseek-provider@2026.7.1"}
	image, err := Image(base, plugins)
	if err != nil || !strings.HasPrefix(image, "aries-local/openclaw:2026.7.1-plugins-") {
		t.Fatalf("Image = %q, %v", image, err)
	}
	other, _ := Image(base, []string{"@openclaw/deepseek-provider@2026.7.2"})
	if other == image {
		t.Fatal("a different plugin pin kept the same image")
	}
	args, err := PluginBuildArgs(base, plugins)
	if err != nil || args["BASE"] != base || args["PLUGINS"] != plugins[0] {
		t.Fatalf("PluginBuildArgs = %v, %v", args, err)
	}
	for _, unpinned := range []string{"@openclaw/deepseek-provider", "@openclaw/deepseek-provider@^2026.7.1", "@openclaw/deepseek-provider@latest", "x@1.2.3; rm -rf /"} {
		if _, err := Image(base, []string{unpinned}); err == nil {
			t.Errorf("unpinned plugin %q accepted", unpinned)
		}
	}
	if _, err := Image("ghcr.io/openclaw/openclaw:latest", plugins); err == nil {
		t.Error("an unpinned base was accepted")
	}
}
