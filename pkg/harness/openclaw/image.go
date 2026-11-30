package openclaw

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/distribution/reference"

	"github.com/hyscale-lab/aries/pkg/containerimage"
)

const localImageRepo = "aries-local/openclaw"

// PluginDockerfile derives the image ARIES runs from the pinned OpenClaw image
// by installing provider plugins ahead of time; its BASE and PLUGINS
// arguments come from PluginBuildArgs.
//
// With DEEPSEEK_API_KEY set, OpenClaw's start-up doctor installs the DeepSeek
// provider plugin from npm unless OpenClaw's installed-plugin index already
// lists it, and ARIES gives every harness fresh state, so every start would
// download it again: about 38 s of a 50 s start, and a dependency on the npm
// registry. `openclaw plugins install` records each plugin in the image's
// state under /home/node/.openclaw, which ARIES adds to without replacing.
// The plugin's own config file there is not the one ARIES runs with.
const PluginDockerfile = `ARG BASE
FROM ${BASE}
ARG PLUGINS
RUN for spec in $PLUGINS; do \
      OPENCLAW_CONFIG_PATH=/home/node/.openclaw/openclaw.json openclaw plugins install "$spec" || exit 1; \
    done
`

// pinnedPlugin is an npm package at an exact version, such as
// @openclaw/deepseek-provider@2026.7.1.
var pinnedPlugin = regexp.MustCompile(`^(@[a-z0-9][a-z0-9._-]*/)?[a-z0-9][a-z0-9._-]*@[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$`)

// PluginBuildArgs fills PluginDockerfile's arguments.
func PluginBuildArgs(base string, plugins []string) (map[string]string, error) {
	if len(plugins) == 0 {
		return nil, errors.New("OpenClaw has no provider plugins to install")
	}
	for _, plugin := range plugins {
		if !pinnedPlugin.MatchString(plugin) {
			return nil, fmt.Errorf("OpenClaw provider plugin %q must be an npm package at an exact version", plugin)
		}
	}
	return map[string]string{"BASE": base, "PLUGINS": strings.Join(plugins, " ")}, nil
}

// Image is the image ARIES runs: the pinned image itself, or, with provider
// plugins, the image ARIES builds from it with PluginDockerfile during
// preparation. The suffix hashes the base, the plugins and the recipe, so a
// change to any of them gets its own image.
func Image(base string, plugins []string) (string, error) {
	if err := containerimage.ValidatePinnedTagOnly(base); err != nil {
		return "", fmt.Errorf("OpenClaw image: %w", err)
	}
	if len(plugins) == 0 {
		return base, nil
	}
	args, err := PluginBuildArgs(base, plugins)
	if err != nil {
		return "", err
	}
	named, err := reference.ParseNormalizedNamed(base)
	if err != nil {
		return "", fmt.Errorf("OpenClaw image: %w", err)
	}
	tagged, ok := named.(reference.Tagged)
	if !ok {
		return "", errors.New("OpenClaw image must include an explicit tag")
	}
	sum := sha256.Sum256([]byte(args["BASE"] + "\n" + args["PLUGINS"] + "\n" + PluginDockerfile))
	tag := tagged.Tag() + "-plugins-" + hex.EncodeToString(sum[:])[:12]
	if len(tag) > 128 {
		return "", fmt.Errorf("OpenClaw image tag %q is too long to derive a local tag from", tagged.Tag())
	}
	image := localImageRepo + ":" + tag
	if err := containerimage.ValidatePinnedTagOnly(image); err != nil {
		return "", fmt.Errorf("derived OpenClaw image: %w", err)
	}
	return image, nil
}
