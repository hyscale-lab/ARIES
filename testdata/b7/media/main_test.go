package main

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"

	"github.com/moby/moby/client"
)

func TestPackaged(t *testing.T) {
	const name = "aries-guest"
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	body := []byte("candidate")
	if err := w.WriteHeader(&tar.Header{Name: name, Size: int64(len(body))}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(body); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := packaged(bytes.NewReader(b.Bytes()), name, body); err != nil {
		t.Fatal(err)
	}
	if packaged(bytes.NewReader(b.Bytes()), name, []byte("modified")) == nil {
		t.Fatal("accepted different bytes")
	}
}
func TestNonrootArchive(t *testing.T) {
	const base = "docker.io/library/aries-debian:b7-1"
	archive, err := nonrootArchive(base)
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(bytes.NewReader(archive))
	h, err := tr.Next()
	if err != nil || h.Name != "Dockerfile" || h.Mode != dockerfileMode {
		t.Fatal("context", h, err)
	}
	recipe, err := io.ReadAll(tr)
	if err != nil || string(recipe) != "FROM "+base+"\nUSER "+nonrootUser+"\n" {
		t.Fatal("recipe", string(recipe), err)
	}
	if _, err := tr.Next(); err != io.EOF {
		t.Fatal("the context has a second entry", err)
	}
}

const (
	// smallBlob is the size under which the test keeps a blob of the archive:
	// a manifest or a config. Layers of an image are larger.
	smallBlob = 64 << 10
	// oneImage is the number of images for one platform in an archive of one platform.
	oneImage = 1
)

// TestPlatformSave needs the pinned task image in the local daemon. The
// archive of one platform must be loadable on a node of this platform: it
// names no image of another platform, and each manifest that it names has its
// config and its layers in the archive. B7 could not load an archive of the
// whole index, because it lacked the layers of the other platforms.
func TestPlatformSave(t *testing.T) {
	if os.Getenv("MEDIA_SOCKET_TEST") == "" {
		t.Skip("requires the pinned task image in the local daemon")
	}
	ctx, cancel := context.WithTimeout(t.Context(), limit)
	defer cancel()
	c, err := client.New(client.WithHost("unix:///var/run/docker.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	archive, err := c.ImageSave(ctx, []string{debian}, client.ImageSaveWithPlatforms(nodePlatform()))
	if err != nil {
		t.Fatal(err)
	}
	defer archive.Close()
	type blob struct{ Digest string }
	var index struct {
		Manifests []struct {
			Digest   string                            `json:"digest"`
			Platform struct{ OS, Architecture string } `json:"platform"`
		} `json:"manifests"`
	}
	blobs, small := map[string]bool{}, map[string][]byte{}
	tr := tar.NewReader(archive)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		hex, ok := strings.CutPrefix(h.Name, "blobs/sha256/")
		if !ok {
			if h.Name == "index.json" {
				body, err := io.ReadAll(tr)
				if err != nil {
					t.Fatal(err)
				}
				if err := json.Unmarshal(body, &index); err != nil {
					t.Fatal(err)
				}
			}
			continue
		}
		blobs[hex] = true
		if h.Size <= smallBlob {
			small[hex], err = io.ReadAll(tr)
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	images := 0
	for _, entry := range index.Manifests {
		// A manifest without a platform is an attestation of the image.
		if entry.Platform.OS != "" {
			if entry.Platform.OS != nodePlatform().OS || entry.Platform.Architecture != nodePlatform().Architecture {
				t.Fatalf("the archive names an image for %s/%s", entry.Platform.OS, entry.Platform.Architecture)
			}
			images++
		}
		_, hex, _ := strings.Cut(entry.Digest, ":")
		var manifest struct {
			Config blob
			Layers []blob
		}
		if err := json.Unmarshal(small[hex], &manifest); err != nil {
			t.Fatalf("the archive lacks the manifest %s: %v", entry.Digest, err)
		}
		for _, part := range append([]blob{manifest.Config}, manifest.Layers...) {
			if _, hex, _ := strings.Cut(part.Digest, ":"); !blobs[hex] {
				t.Fatalf("the archive lacks %s of the manifest %s", part.Digest, entry.Digest)
			}
		}
	}
	if images != oneImage {
		t.Fatalf("the archive names %d images, want %d for linux/%s", images, oneImage, runtime.GOARCH)
	}
	t.Logf("the archive names one image for linux/%s and %d manifests in all", runtime.GOARCH, len(index.Manifests))
}

func TestArchiveMode(t *testing.T) {
	if os.Getenv("MEDIA_SOCKET_TEST") == "" {
		t.Skip("requires the pinned task image in the local daemon")
	}
	// The procedure of the operator runs with umask 077 and gives the helper
	// to root. The archive must still be readable by the operator, who has no
	// sudo for it: the operator hashes it and gives it to kind.
	previous := syscall.Umask(0o077)
	defer syscall.Umask(previous)
	ctx, cancel := context.WithTimeout(t.Context(), limit)
	defer cancel()
	c, err := client.New(client.WithHost("unix:///var/run/docker.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	file := filepath.Join(t.TempDir(), "sandbox.tar")
	if err := saveArchive(ctx, c, debian, file); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(file)
	if err != nil || info.Mode().Perm() != archiveMode {
		t.Fatalf("the archive has mode %v, want %v: %v", info.Mode().Perm(), archiveMode, err)
	}
	if archiveMode.Perm()&0o400 == 0 || archiveMode == private {
		t.Fatal("the archive must be readable by the operator and must not have the private mode")
	}
}
