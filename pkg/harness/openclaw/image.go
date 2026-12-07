package openclaw

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"

	"github.com/distribution/reference"

	"github.com/hyscale-lab/aries/pkg/containerimage"
)

const voiceFrontendImageRepo = "aries-local/openclaw-voicefrontend"

// VoiceFrontendDockerfile derives the voice-frontend image from the pinned
// OpenClaw image. The base ships Node 24 and npm, which satisfy
// qwen-audio-agent's engines, so the image only adds the pinned Gateway
// release; OpenClaw itself, its ACP bridge and the runtime user are the
// base's.
const VoiceFrontendDockerfile = `ARG BASE
FROM ${BASE}
ARG QWEN_AUDIO_AGENT
USER root
RUN npm install -g --no-fund --no-audit "qwen-audio-agent@$QWEN_AUDIO_AGENT" \
    && qwenaudio --version
USER node
`

var npmVersion = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)

// VoiceFrontendBuildArgs fills VoiceFrontendDockerfile's arguments.
func VoiceFrontendBuildArgs(openClawImage, qwenAudioAgent string) (map[string]string, error) {
	if !npmVersion.MatchString(qwenAudioAgent) {
		return nil, errors.New("voice-frontend mode requires a pinned qwen_audio_agent release in the version catalog")
	}
	return map[string]string{"BASE": openClawImage, "QWEN_AUDIO_AGENT": qwenAudioAgent}, nil
}

// VoiceFrontendImage is the tag of the voice-frontend image derived from the
// pinned openClawImage. The suffix names the release and hashes the build
// arguments and the recipe, so a change to any of them gets its own image.
func VoiceFrontendImage(openClawImage, qwenAudioAgent string) (string, error) {
	if err := containerimage.ValidatePinnedTagOnly(openClawImage); err != nil {
		return "", fmt.Errorf("OpenClaw image: %w", err)
	}
	args, err := VoiceFrontendBuildArgs(openClawImage, qwenAudioAgent)
	if err != nil {
		return "", err
	}
	named, err := reference.ParseNormalizedNamed(openClawImage)
	if err != nil {
		return "", fmt.Errorf("OpenClaw image: %w", err)
	}
	tagged, ok := named.(reference.Tagged)
	if !ok {
		return "", errors.New("OpenClaw image must include an explicit tag")
	}
	sum := sha256.New()
	for _, value := range []string{args["BASE"], args["QWEN_AUDIO_AGENT"], VoiceFrontendDockerfile} {
		fmt.Fprintf(sum, "%d\n%s\n", len(value), value)
	}
	tag := "qaa" + qwenAudioAgent + "-" + hex.EncodeToString(sum.Sum(nil))[:12] + "-" + tagged.Tag()
	if len(tag) > 128 {
		tag = tag[:128]
	}
	image := voiceFrontendImageRepo + ":" + tag
	if err := containerimage.ValidatePinnedTagOnly(image); err != nil {
		return "", fmt.Errorf("derived voice-frontend image: %w", err)
	}
	return image, nil
}
