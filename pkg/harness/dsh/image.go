package dsh

import (
	"crypto/sha256"
	"embed"
	"fmt"
	"regexp"

	"github.com/hyscale-lab/aries/pkg/containerimage"
)

//go:embed lifecycle.mjs subprocess-extension.mjs helper-extension.mjs task-runtime.mjs
var extensionFiles embed.FS

var extensionNames = [...]string{"lifecycle.mjs", "subprocess-extension.mjs", "helper-extension.mjs", "task-runtime.mjs"}

func ImageFiles() map[string][]byte {
	files := make(map[string][]byte, len(extensionNames))
	for _, name := range extensionNames {
		files[name], _ = extensionFiles.ReadFile(name)
	}
	return files
}

// Dockerfile installs released DSH packages and ships the ARIES extension as
// separate files. The npm artifacts, including the SSH helper, are unmodified.
const Dockerfile = `ARG BASE
FROM ${BASE}
ARG DSH_VERSION
RUN apt-get update && apt-get install -y --no-install-recommends openssh-client python3 make g++ \
    && rm -rf /var/lib/apt/lists/*
RUN npm install --prefix /opt/dsh --no-audit --no-fund --save-exact \
    @deepseek-ai/dsh@${DSH_VERSION} @deepseek-ai/dsh-ssh@${DSH_VERSION} \
    @deepseek-ai/dsh-fs-ssh@${DSH_VERSION} @deepseek-ai/dsh-subprocess-ssh@${DSH_VERSION} \
    @deepseek-ai/dsh-sandbox-ssh@${DSH_VERSION}
RUN mkdir -p /opt/aries/helper && npm install --prefix /opt/aries/helper --no-audit --no-fund --save-exact \
    @deepseek-ai/dsh-ssh@${DSH_VERSION} @deepseek-ai/dsh-ptc-runtime-node@${DSH_VERSION} \
    && cp /usr/local/bin/node /opt/aries/helper/node \
    && printf '%s\n' 'import {createConnection} from "node:net"; const s=createConnection({path:process.argv[2],allowHalfOpen:true}); s.on("error",e=>{console.error(e.message);process.exitCode=1;process.stdin.destroy();}); process.stdin.pipe(s); s.pipe(process.stdout); s.on("end",()=>process.stdin.destroy());' > /opt/aries/helper/stream.mjs
COPY lifecycle.mjs subprocess-extension.mjs /opt/dsh/
COPY helper-extension.mjs task-runtime.mjs /opt/aries/helper/
RUN sha256sum /opt/aries/helper/node_modules/@deepseek-ai/dsh-ssh/lib/helper.js | cut -d' ' -f1 > /opt/aries/dsh-helper.sha256 \
    && tar -czf /opt/aries/dsh-helper.tar.gz -C /opt/aries/helper node node_modules stream.mjs helper-extension.mjs task-runtime.mjs \
    && rm -rf /opt/aries/helper
ENV PATH=/opt/dsh/node_modules/.bin:$PATH
`

func LocalImage(base, version string) (string, error) {
	if err := containerimage.ValidatePinnedTagOnly(base); err != nil {
		return "", fmt.Errorf("DSH base image: %w", err)
	}
	if !regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(?:-[A-Za-z0-9.-]+)?$`).MatchString(version) {
		return "", fmt.Errorf("DSH version must be an explicit release")
	}
	digest := sha256.New()
	fmt.Fprintf(digest, "%s\n%s\n%s", base, version, Dockerfile)
	for _, name := range extensionNames {
		contents, _ := extensionFiles.ReadFile(name)
		fmt.Fprintf(digest, "\n%s\n%d\n", name, len(contents))
		digest.Write(contents)
	}
	return fmt.Sprintf("aries-local/dsh:%s-%x", version, digest.Sum(nil)[:6]), nil
}

func BridgeImage(base, version string) (string, error) {
	image, err := LocalImage(base, version)
	if err != nil {
		return "", err
	}
	return image + "-bridge", nil
}

// VoiceFrontendDockerfile derives the voice-frontend image from the local DSH
// image. Its Node base satisfies qwen-audio-agent's engines, so the image only
// adds the pinned Gateway release; DSH and its ACP profile are the base's.
const VoiceFrontendDockerfile = `ARG BASE
FROM ${BASE}
ARG QWEN_AUDIO_AGENT
RUN npm install -g --no-fund --no-audit "qwen-audio-agent@$QWEN_AUDIO_AGENT" \
    && qwenaudio --version
`

var npmRelease = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)

// VoiceFrontendBuildArgs fills VoiceFrontendDockerfile's arguments from the
// local DSH image's tag and the pinned Gateway release.
func VoiceFrontendBuildArgs(dshImage, qwenAudioAgent string) (map[string]string, error) {
	if !npmRelease.MatchString(qwenAudioAgent) {
		return nil, fmt.Errorf("voice-frontend mode requires a pinned qwen_audio_agent release in the version catalog")
	}
	return map[string]string{"BASE": dshImage, "QWEN_AUDIO_AGENT": qwenAudioAgent}, nil
}

// VoiceFrontendImage is the tag of the voice-frontend image derived from the
// local DSH image: it names the Gateway release and hashes the base tag, the
// release and the recipe, so a change to any of them builds a new image.
func VoiceFrontendImage(base, version, qwenAudioAgent string) (string, error) {
	dshImage, err := LocalImage(base, version)
	if err != nil {
		return "", err
	}
	args, err := VoiceFrontendBuildArgs(dshImage, qwenAudioAgent)
	if err != nil {
		return "", err
	}
	digest := sha256.New()
	for _, value := range []string{args["BASE"], args["QWEN_AUDIO_AGENT"], VoiceFrontendDockerfile} {
		fmt.Fprintf(digest, "%d\n%s\n", len(value), value)
	}
	return fmt.Sprintf("aries-local/dsh-voicefrontend:%s-qaa%s-%x", version, qwenAudioAgent, digest.Sum(nil)[:6]), nil
}
