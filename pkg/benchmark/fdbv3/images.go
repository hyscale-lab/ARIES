package fdbv3

import (
	"crypto/sha256"
	_ "embed"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/hyscale-lab/aries/pkg/containerimage"
)

//go:embed image/tools.Dockerfile
var toolsDockerfile string

//go:embed image/tool_server.py
var toolServerProgram []byte

//go:embed image/eval.Dockerfile
var evalDockerfile string

//go:embed image/aries_eval.py
var evalProgram []byte

const (
	toolsImageRepository = "aries-fdbv3-tools"
	evalImageRepository  = "aries-fdbv3-eval"
	asrModelFile         = "parakeet-tdt-0.6b-v2.nemo"
)

// toolImageUpstreamFiles are the pinned v3 files the tool server imports
// (mock_apis.py imports latency_injector.py).
var toolImageUpstreamFiles = []string{"mock_apis.py", "latency_injector.py"}

// evalImageUpstreamFiles are the pinned v3 files evaluation runs or reads.
var evalImageUpstreamFiles = []string{
	"run_tool_benchmark.py",
	"run_tool_benchmark_all_released.py",
	"evaluate_tool_calls.py",
	"evaluate_pass_rate.py",
	"analyze_tool_latency.py",
	"benchmark_data_v2.json",
}

// ImageSpec is one image the setup step builds if missing: the deployment
// builds Dockerfile with Files as its context and BuildArgs, from Base.
type ImageSpec struct {
	Image      string
	Base       string
	Dockerfile string
	Files      map[string][]byte
	BuildArgs  map[string]string
}

type imageSet struct {
	tools ImageSpec
	eval  ImageSpec
}

// images are the tags a loaded catalog uses.
type images struct {
	tools string
	eval  string
}

// Images returns the tool-server and evaluation images for a prepared root.
// Their tags carry the code revision and a digest of everything that goes
// into the build, so a changed pin or file builds a new image rather than
// reusing a stale one.
func Images(root string, pins Pins) ([]ImageSpec, error) {
	set, err := imageSpecs(root, pins)
	if err != nil {
		return nil, err
	}
	return []ImageSpec{set.tools, set.eval}, nil
}

func imageSpecs(root string, pins Pins) (imageSet, error) {
	if err := pins.Validate(); err != nil {
		return imageSet{}, err
	}
	upstream := func(names []string, prefix string, files map[string][]byte) error {
		for _, name := range names {
			content, err := os.ReadFile(filepath.Join(root, codeDir, "v3", name))
			if err != nil {
				return fmt.Errorf("read pinned fdbv3 file v3/%s: %w", name, err)
			}
			files[prefix+name] = content
		}
		return nil
	}
	toolFiles := map[string][]byte{"tool_server.py": toolServerProgram}
	if err := upstream(toolImageUpstreamFiles, "", toolFiles); err != nil {
		return imageSet{}, err
	}
	evalFiles := map[string][]byte{"aries_eval.py": evalProgram}
	if err := upstream(evalImageUpstreamFiles, "v3/", evalFiles); err != nil {
		return imageSet{}, err
	}
	tools, err := imageSpec(toolsImageRepository, pins, toolsDockerfile, toolFiles, map[string]string{
		"BASE": pins.BaseImage, "MCP_VERSION": pins.MCP,
	})
	if err != nil {
		return imageSet{}, err
	}
	eval, err := imageSpec(evalImageRepository, pins, evalDockerfile, evalFiles, map[string]string{
		"BASE": pins.BaseImage, "TORCH_VERSION": pins.Torch, "NEMO_VERSION": pins.NeMoToolkit,
		"OPENAI_VERSION": pins.OpenAI, "PYDUB_VERSION": pins.Pydub, "DOTENV_VERSION": pins.PythonDotenv,
		"ASR_MODEL": pins.ASRModel, "ASR_FILE": asrModelFile, "ASR_REVISION": pins.ASRModelRevision, "ASR_SHA256": pins.ASRModelSHA256,
	})
	if err != nil {
		return imageSet{}, err
	}
	return imageSet{tools: tools, eval: eval}, nil
}

func imageSpec(repository string, pins Pins, dockerfile string, files map[string][]byte, args map[string]string) (ImageSpec, error) {
	image := repository + ":" + pins.CodeRevision[:12] + "-" + buildDigest(dockerfile, files, args)[:12]
	if err := containerimage.ValidatePinnedTagOnly(image); err != nil {
		return ImageSpec{}, fmt.Errorf("derived fdbv3 image: %w", err)
	}
	return ImageSpec{Image: image, Base: pins.BaseImage, Dockerfile: dockerfile, Files: files, BuildArgs: args}, nil
}

// buildDigest hashes each input with its length, in a fixed order.
func buildDigest(dockerfile string, files map[string][]byte, args map[string]string) string {
	sum := sha256.New()
	write := func(value []byte) {
		var length [8]byte
		binary.BigEndian.PutUint64(length[:], uint64(len(value)))
		sum.Write(length[:])
		sum.Write(value)
	}
	write([]byte(dockerfile))
	for _, name := range slices.Sorted(maps.Keys(files)) {
		write([]byte(name))
		write(files[name])
	}
	for _, name := range slices.Sorted(maps.Keys(args)) {
		write([]byte(name))
		write([]byte(args[name]))
	}
	return hex.EncodeToString(sum.Sum(nil))
}
