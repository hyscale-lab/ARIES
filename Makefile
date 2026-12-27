.PHONY: build test test-race lint integration run setup k8s-cluster k8s-images k8s-clean k8s-prune charts-lint charts-template

PROFILE ?= profiles/openclaw-tb2-fix-git-deepseek.json

export GOCACHE ?= $(CURDIR)/.cache/go-build
export GOMODCACHE ?= $(CURDIR)/.cache/go-mod

build:
	mkdir -p bin
	go build -o bin/aries ./cmd/aries
	CGO_ENABLED=0 go build -o bin/aries-ssh-client ./cmd/aries-ssh-client
	CGO_ENABLED=0 go build -o bin/aries-codex-ssh ./cmd/aries-codex-ssh
	CGO_ENABLED=0 go build -o bin/aries-bridge ./cmd/aries-bridge
	CGO_ENABLED=0 go build -o bin/aries-guest ./cmd/aries-guest

test:
	go test -v ./...

test-race:
	go test -race ./...

lint:
	test -z "$$(gofmt -l $$(find cmd internal pkg scripts -name '*.go' -type f))"
	go vet ./...

integration: bridge-image
	ARIES_SSH_CLIENT=$(CURDIR)/bin/aries-ssh-client ARIES_CODEX_SSH_CLIENT=$(CURDIR)/bin/aries-codex-ssh go test -p=1 -count=1 -tags=integration ./...

# Real-instance tests of the Apptainer provider, on a host with Apptainer:
#   make integration-apptainer ARIES_APPTAINER_TEST_IMAGE=/path/to/image.sif
.PHONY: integration-apptainer
integration-apptainer:
	test -n "$(ARIES_APPTAINER_TEST_IMAGE)"
	ARIES_APPTAINER_TEST_IMAGE="$(ARIES_APPTAINER_TEST_IMAGE)" go test -count=1 -tags=apptainer -run Real ./pkg/deployment/apptainer

run: build
	./bin/aries $(PROFILE)

# Optional prewarm: validate the profile and prepare benchmark/image inputs
# without contacting or starting the configured model service.
setup: build
	./bin/aries setup $(PROFILE)

# Compiler and plugins are pinned; generated bindings are checked into the tree.
PROTOC_VERSION := 29.3
PROTOC := $(CURDIR)/.cache/protobuf/bin/protoc
PROTOC_GEN_GO_VERSION := v1.36.6
PROTOC_GEN_GO_GRPC_VERSION := v1.5.1
GRPCIO_TOOLS_VERSION := 1.81.1
PROTOBUF_PYTHON_VERSION := 6.33.5
PROTO_PYTHON := $(CURDIR)/.cache/protobuf/python/bin/python
E2B_PROTO_DIR := pkg/bridge/grpc/e2b
E2B_UPSTREAM_PROTOS := process/process.proto filesystem/filesystem.proto
# Set Go imports without changing the pinned E2B sources.
E2B_GO_IMPORTS := $(foreach path,$(E2B_UPSTREAM_PROTOS),M$(path)=github.com/hyscale-lab/aries/$(E2B_PROTO_DIR)/$(patsubst %/,%,$(dir $(path))))
.PHONY: proto-tools proto
proto-tools:
	mkdir -p .cache/protobuf
	curl -fL -o .cache/protobuf/protoc.zip https://github.com/protocolbuffers/protobuf/releases/download/v$(PROTOC_VERSION)/protoc-$(PROTOC_VERSION)-linux-x86_64.zip
	echo '3e866620c5be27664f3d2fa2d656b5f3e09b5152b42f1bedbf427b333e90021a  .cache/protobuf/protoc.zip' | sha256sum -c -
	unzip -qo .cache/protobuf/protoc.zip -d .cache/protobuf
	GOBIN=$(CURDIR)/.cache/protobuf/bin go install google.golang.org/protobuf/cmd/protoc-gen-go@$(PROTOC_GEN_GO_VERSION)
	GOBIN=$(CURDIR)/.cache/protobuf/bin go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@$(PROTOC_GEN_GO_GRPC_VERSION)
	uv venv --python python3 .cache/protobuf/python
	UV_CACHE_DIR=$(CURDIR)/.cache/uv uv pip install --python $(PROTO_PYTHON) grpcio-tools==$(GRPCIO_TOOLS_VERSION) grpcio==$(GRPCIO_TOOLS_VERSION) protobuf==$(PROTOBUF_PYTHON_VERSION)

proto:
	test "$$($(CURDIR)/.cache/protobuf/bin/protoc-gen-go --version)" = 'protoc-gen-go $(PROTOC_GEN_GO_VERSION)'
	test "$$($(CURDIR)/.cache/protobuf/bin/protoc-gen-go-grpc --version)" = 'protoc-gen-go-grpc $(patsubst v%,%,$(PROTOC_GEN_GO_GRPC_VERSION))'
	test "$$($(PROTOC) --version)" = 'libprotoc $(PROTOC_VERSION)'
	PATH=$(CURDIR)/.cache/protobuf/bin:$$PATH $(PROTOC) --go_out=. --go_opt=paths=source_relative --go-grpc_out=. --go-grpc_opt=paths=source_relative pkg/bridge/control/v1/control.proto pkg/bridge/grpc/v1/sandbox.proto
	PATH=$(CURDIR)/.cache/protobuf/bin:$$PATH $(PROTOC) -I $(E2B_PROTO_DIR) \
		--go_out=$(E2B_PROTO_DIR) --go_opt=paths=source_relative $(addprefix --go_opt=,$(E2B_GO_IMPORTS)) \
		--go-grpc_out=$(E2B_PROTO_DIR) --go-grpc_opt=paths=source_relative $(addprefix --go-grpc_opt=,$(E2B_GO_IMPORTS)) \
		$(E2B_UPSTREAM_PROTOS) transfer/transfer.proto
	test "$$($(PROTO_PYTHON) -c 'from importlib.metadata import version; print(version("grpcio-tools"))')" = '$(GRPCIO_TOOLS_VERSION)'
	test "$$($(PROTO_PYTHON) -c 'from importlib.metadata import version; print(version("grpcio"))')" = '$(GRPCIO_TOOLS_VERSION)'
	test "$$($(PROTO_PYTHON) -c 'from importlib.metadata import version; print(version("protobuf"))')" = '$(PROTOBUF_PYTHON_VERSION)'
	$(PROTO_PYTHON) -m grpc_tools.protoc -I pkg/bridge/grpc/v1 --python_out=pkg/harness/hermes/plugin --grpc_python_out=pkg/harness/hermes/plugin pkg/bridge/grpc/v1/sandbox.proto
	$(PROTO_PYTHON) -I -c 'from pathlib import Path; p = Path("pkg/harness/hermes/plugin/sandbox_pb2_grpc.py"); text = p.read_text(); old = "import sandbox_pb2 as sandbox__pb2"; assert text.count(old) == 1, "generated import changed"; p.write_text(text.replace(old, "from . import sandbox_pb2 as sandbox__pb2"))'
	$(PROTO_PYTHON) -m grpc_tools.protoc -I $(E2B_PROTO_DIR)/process --python_out=pkg/harness/hermes/plugin --grpc_python_out=pkg/harness/hermes/plugin process.proto
	$(PROTO_PYTHON) -I -c 'from pathlib import Path; p = Path("pkg/harness/hermes/plugin/process_pb2_grpc.py"); text = p.read_text(); old = "import process_pb2 as process__pb2"; assert text.count(old) == 1, "generated import changed"; p.write_text(text.replace(old, "from . import process_pb2 as process__pb2"))'
	$(PROTO_PYTHON) -m grpc_tools.protoc -I $(E2B_PROTO_DIR) --python_out=pkg/harness/hermes/plugin --grpc_python_out=pkg/harness/hermes/plugin filesystem/filesystem.proto transfer/transfer.proto
	$(PROTO_PYTHON) -I -c 'from pathlib import Path; root = Path("pkg/harness/hermes/plugin"); names = ["filesystem/filesystem_pb2.py", "filesystem/filesystem_pb2_grpc.py", "transfer/transfer_pb2.py", "transfer/transfer_pb2_grpc.py"]; texts = [(root / name).read_text() for name in names]; assert sum(text.count("from filesystem import filesystem_pb2") for text in texts) == 2 and sum(text.count("from transfer import transfer_pb2") for text in texts) == 1, "generated import changed"; flat = lambda text: text.replace("from filesystem import filesystem_pb2", "from . import filesystem_pb2").replace("from transfer import transfer_pb2", "from . import transfer_pb2"); [(root / Path(name).name).write_text(flat(text)) for name, text in zip(names, texts)]; [(root / name).unlink() for name in names]; [(root / name).rmdir() for name in ("filesystem", "transfer")]'

.PHONY: bridge-image
bridge-image: build
	go run ./scripts/build-bridge-image

# Build a cluster with Invitro's setup and apply ARIES to it. NODES lists SSH
# targets: the master, the runner (Invitro's loader node), then the workers.
#   make k8s-cluster NODES="user@master user@runner user@worker1"
k8s-cluster:
	./k8s/create-cluster.sh $(K8S_FLAGS) $(NODES)

# Build the bridge and Hermes images for the cluster and push them. REGISTRY is
# a repository prefix; log in with docker login first.
#   make k8s-images REGISTRY=docker.io/user
#   make k8s-images REGISTRY=docker.io/user K8S_IMAGES_FLAGS="--kube-version 1.34.3"
k8s-images:
	./k8s/publish-images.sh $(K8S_IMAGES_FLAGS) $(REGISTRY)

# Remove the pods, services and NetworkPolicies an interrupted runner left
# behind. Every run's objects carry the same label, so this also stops any run
# still in progress in the namespace. The chart's own objects are kept.
#   make k8s-clean NAMESPACE=aries
NAMESPACE ?= aries
k8s-clean:
	kubectl -n $(NAMESPACE) delete pods,services,networkpolicies \
	  -l app.kubernetes.io/managed-by=aries --ignore-not-found --wait

# Remove what Invitro installs for its serverless experiments and ARIES does not
# use: Knative, Istio, MetalLB, vHive's registry and the pushgateway. Needs
# cluster-admin access. K8S_PRUNE_FLAGS="--dry-run" lists it without changing it.
#   make k8s-prune K8S_PRUNE_FLAGS="--dry-run"
k8s-prune:
	./k8s/prune-invitro.sh $(K8S_PRUNE_FLAGS)

# Render the chart without a cluster. Catches template errors and, with
# --dry-run, schema problems that only show up once values are merged.
# HELM is the helm binary to use; override it if yours is not on PATH.
HELM ?= helm
charts-lint:
	$(HELM) lint ./k8s/aries

charts-template:
	$(HELM) template aries ./k8s/aries -n aries \
	  -f ./k8s/aries/values-local.yaml >/dev/null
	$(HELM) template aries ./k8s/aries -n aries \
	  -f ./k8s/aries/values-cluster.yaml --set registry.dockerconfigjson='{}' >/dev/null
	@echo "charts render"
