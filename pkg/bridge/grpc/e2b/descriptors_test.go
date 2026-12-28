package e2b_test

import (
	"crypto/sha256"
	"fmt"
	"os"
	"testing"

	_ "github.com/hyscale-lab/aries/pkg/bridge/grpc/e2b/filesystem"
	_ "github.com/hyscale-lab/aries/pkg/bridge/grpc/e2b/process"
	"google.golang.org/protobuf/encoding/prototext"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"
)

var upstreamDigests = map[string]string{
	"process/process.proto":       "8edd9358c7dbfcad96796b3f0ed8d14c262b8b14d6bc7d5e84d468941511b8e0",
	"filesystem/filesystem.proto": "5024f6f6c9a62cab94e29a209389313fd259c8eaa847b5093356308dc2f711b9",
}

func TestUpstreamDescriptors(t *testing.T) {
	pinned := loadDescriptors(t, "testdata/upstream.pb")
	for path, digest := range upstreamDigests {
		t.Run(path, func(t *testing.T) {
			source, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if got := fmt.Sprintf("%x", sha256.Sum256(source)); got != digest {
				t.Fatalf("source SHA-256 = %s, want %s", got, digest)
			}
			want := fileDescriptor(t, pinned, path)
			got := fileDescriptor(t, protoregistry.GlobalFiles, path)
			if !proto.Equal(got, want) {
				t.Fatalf("descriptor differs from pinned upstream:\ngot:\n%s\nwant:\n%s",
					prototext.Format(got), prototext.Format(want))
			}
		})
	}
}

func loadDescriptors(t *testing.T, path string) *protoregistry.Files {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	set := new(descriptorpb.FileDescriptorSet)
	if err := proto.Unmarshal(data, set); err != nil {
		t.Fatal(err)
	}
	files, err := protodesc.NewFiles(set)
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func fileDescriptor(t *testing.T, files *protoregistry.Files, path string) *descriptorpb.FileDescriptorProto {
	t.Helper()
	file, err := files.FindFileByPath(path)
	if err != nil {
		t.Fatal(err)
	}
	return protodesc.ToFileDescriptorProto(file)
}

func serviceDescriptor(t *testing.T, files *protoregistry.Files, name protoreflect.FullName) protoreflect.ServiceDescriptor {
	t.Helper()
	desc, err := files.FindDescriptorByName(name)
	if err != nil {
		t.Fatal(err)
	}
	service, ok := desc.(protoreflect.ServiceDescriptor)
	if !ok {
		t.Fatalf("%s is not a service", name)
	}
	return service
}
