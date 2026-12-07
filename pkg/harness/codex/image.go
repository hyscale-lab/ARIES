package codex

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"

	"github.com/distribution/reference"

	"github.com/hyscale-lab/aries/pkg/containerimage"
)

const voiceFrontendImageRepo = "aries-local/codex-voicefrontend"

// nodeRoot is where the image unpacks Node; the Gateway, codex-acp and the
// runtime's PATH use it.
const nodeRoot = "/opt/node"

// VoiceFrontendPins are the codex block's voice-frontend pins: the Node
// release (with the SHA-256 of each architecture's official tarball), the
// codex-acp adapter release, and the qwen-audio-agent release.
type VoiceFrontendPins struct {
	Node           string
	NodeSHA256     map[string]string // by Go architecture: amd64, arm64
	CodexACP       string
	QwenAudioAgent string
}

// VoiceFrontendDockerfile derives the voice-frontend image from the pinned
// Codex runtime image, which has no Node. It unpacks Node's official tarball
// after checking its SHA-256, then installs the pinned Gateway and codex-acp,
// which starts the Codex App Server from CODEX_PATH (the staged, pinned CLI).
// codex-acp's own Codex dependency is deleted, so the adapter can only run
// the staged CLI, and the image carries no other `codex`.
const VoiceFrontendDockerfile = `ARG BASE
FROM ${BASE}
ARG NODE_URL
ARG NODE_SHA256
ARG QWEN_AUDIO_AGENT
ARG CODEX_ACP
ADD ${NODE_URL} /tmp/node.tar.gz
RUN printf '%s  /tmp/node.tar.gz\n' "$NODE_SHA256" | sha256sum -c - \
    && mkdir -p ` + nodeRoot + ` \
    && tar -xzf /tmp/node.tar.gz -C ` + nodeRoot + ` --strip-components=1 --no-same-owner \
    && rm /tmp/node.tar.gz
ENV PATH=` + nodeRoot + `/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
RUN npm install -g --no-fund --no-audit "qwen-audio-agent@$QWEN_AUDIO_AGENT" "@agentclientprotocol/codex-acp@$CODEX_ACP" \
    && rm -rf ` + nodeRoot + `/lib/node_modules/@agentclientprotocol/codex-acp/node_modules/@openai \
    && npm cache clean --force \
    && qwenaudio --version && codex-acp --version \
    && if command -v codex; then echo "unexpected codex on PATH" >&2; exit 1; fi
`

var npmVersion = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)
var sha256Pattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

// nodeArchitectures maps Go architectures to Node's tarball names; the
// Codex CLI ARIES stages is built for the same two.
var nodeArchitectures = map[string]string{"amd64": "x64", "arm64": "arm64"}

// VoiceFrontendBuildArgs fills VoiceFrontendDockerfile's arguments for an
// image of the Go architecture arch.
func VoiceFrontendBuildArgs(base string, pins VoiceFrontendPins, arch string) (map[string]string, error) {
	if !npmVersion.MatchString(pins.QwenAudioAgent) {
		return nil, errors.New("Codex voice-frontend mode requires a pinned qwen_audio_agent release in the version catalog")
	}
	if !npmVersion.MatchString(pins.CodexACP) {
		return nil, errors.New("Codex voice-frontend mode requires a pinned codex.codex_acp release in the version catalog")
	}
	if !npmVersion.MatchString(pins.Node) {
		return nil, errors.New("Codex voice-frontend mode requires a pinned codex.node release in the version catalog")
	}
	nodeArch, ok := nodeArchitectures[arch]
	if !ok {
		return nil, fmt.Errorf("Codex voice-frontend mode does not support architecture %q", arch)
	}
	checksum := pins.NodeSHA256[arch]
	if !sha256Pattern.MatchString(checksum) {
		return nil, fmt.Errorf("Codex voice-frontend mode requires codex.node_sha256.%s in the version catalog", arch)
	}
	return map[string]string{
		"BASE":             base,
		"NODE_URL":         "https://nodejs.org/dist/v" + pins.Node + "/node-v" + pins.Node + "-linux-" + nodeArch + ".tar.gz",
		"NODE_SHA256":      checksum,
		"QWEN_AUDIO_AGENT": pins.QwenAudioAgent,
		"CODEX_ACP":        pins.CodexACP,
	}, nil
}

// VoiceFrontendImage is the tag of the voice-frontend image derived from base,
// the pinned Codex runtime image. It names the pins and hashes the build
// arguments and the recipe, so a change to either gets its own image.
func VoiceFrontendImage(base string, pins VoiceFrontendPins, arch string) (string, error) {
	if err := containerimage.ValidatePinnedTagOnly(base); err != nil {
		return "", fmt.Errorf("Codex voice-frontend base image: %w", err)
	}
	args, err := VoiceFrontendBuildArgs(base, pins, arch)
	if err != nil {
		return "", err
	}
	named, err := reference.ParseNormalizedNamed(base)
	if err != nil {
		return "", fmt.Errorf("Codex voice-frontend base image: %w", err)
	}
	tagged, ok := named.(reference.Tagged)
	if !ok {
		return "", errors.New("Codex voice-frontend base image must include an explicit tag")
	}
	sum := sha256.New()
	for _, value := range []string{args["BASE"], args["NODE_URL"], args["NODE_SHA256"], args["QWEN_AUDIO_AGENT"], args["CODEX_ACP"], VoiceFrontendDockerfile} {
		fmt.Fprintf(sum, "%d\n%s\n", len(value), value)
	}
	tag := "qaa" + pins.QwenAudioAgent + "-acp" + pins.CodexACP + "-node" + pins.Node + "-" + hex.EncodeToString(sum.Sum(nil))[:12] + "-" + tagged.Tag()
	if len(tag) > 128 {
		tag = tag[:128]
	}
	image := voiceFrontendImageRepo + ":" + tag
	if err := containerimage.ValidatePinnedTagOnly(image); err != nil {
		return "", fmt.Errorf("derived Codex voice-frontend image: %w", err)
	}
	return image, nil
}
