package main

import (
	"archive/tar"
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/containerd/errdefs"
	"github.com/hyscale-lab/aries/pkg/deployment/docker"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"io"
	"io/fs"
	"os"
	"path"
	"regexp"
	"runtime"
	"time"
)

const (
	base         = "alpine/k8s:1.34.3"
	debian       = "docker.io/library/debian:12-slim@sha256:abd67ffcfa541b485a3dff59865ab629aa048a6c613e639d36e7456b0b229241"
	nonrootImage = "docker.io/library/aries-debian-nonroot:"
	// nonrootUser is the user of the task image that has a user other than root.
	nonrootUser    = "1000:1000"
	dockerfile     = "Dockerfile"
	dockerfileMode = 0644
	private        = 0600
	// archiveMode is the mode of an archive. The helper runs as root, and the
	// operator has no sudo for the archive: the operator hashes it and gives
	// it to kind. The staging directory of the operator is private.
	archiveMode fs.FileMode = 0o644
	limit                   = 20 * time.Minute
)

// saveArchive writes the archive of ref to a new file. The archive holds the
// platform of this host only: the index of the task image names a blob of
// each other platform that the archive does not hold, and a node cannot load
// that. The mode of the file is set when the file is complete, so that the
// umask of the caller has no effect on it.
func saveArchive(ctx context.Context, c *client.Client, ref, file string) error {
	r, err := c.ImageSave(ctx, []string{ref}, client.ImageSaveWithPlatforms(nodePlatform()))
	if err != nil {
		return err
	}
	out, err := os.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, archiveMode)
	if err != nil {
		return errors.Join(err, r.Close())
	}
	_, copyErr := io.Copy(out, r)
	return errors.Join(copyErr, r.Close(), out.Sync(), out.Close(), os.Chmod(file, archiveMode))
}

// nonrootArchive is the build context of the task image with a user other than
// root: one recipe that derives from the task image and sets the user.
func nonrootArchive(parent string) ([]byte, error) {
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	recipe := "FROM " + parent + "\nUSER " + nonrootUser + "\n"
	if err := w.WriteHeader(&tar.Header{Name: dockerfile, Mode: dockerfileMode, Size: int64(len(recipe))}); err != nil {
		return nil, err
	}
	if _, err := w.Write([]byte(recipe)); err != nil {
		return nil, err
	}
	return b.Bytes(), w.Close()
}

// nodePlatform is the platform of the node that loads the archives.
func nodePlatform() ocispec.Platform {
	return ocispec.Platform{OS: "linux", Architecture: runtime.GOARCH}
}

// buildError reads the stream of a build and returns the error that it reports.
func buildError(r io.Reader) error {
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		var line struct {
			Error       string `json:"error"`
			ErrorDetail *struct {
				Message string `json:"message"`
			} `json:"errorDetail"`
		}
		if json.Unmarshal(scanner.Bytes(), &line) != nil {
			continue
		}
		if line.ErrorDetail != nil {
			return errors.New(line.ErrorDetail.Message)
		}
		if line.Error != "" {
			return errors.New(line.Error)
		}
	}
	return scanner.Err()
}

func check(err error) {
	if err != nil {
		panic(err)
	}
}
func packaged(r io.Reader, name string, body []byte) error {
	tr := tar.NewReader(r)
	h, err := tr.Next()
	if err != nil {
		return err
	}
	hash := sha256.New()
	if _, err = io.Copy(hash, tr); err != nil {
		return err
	}
	if path.Base(h.Name) != name || fmt.Sprintf("%x", hash.Sum(nil)) != fmt.Sprintf("%x", sha256.Sum256(body)) {
		return fmt.Errorf("package mismatch: %s", name)
	}
	fmt.Printf("verified %s %x\n", name, hash.Sum(nil))
	return nil
}
func verify(ctx context.Context, c *client.Client, image string) {
	x, err := c.ContainerCreate(ctx, client.ContainerCreateOptions{Config: &container.Config{Image: image}})
	check(err)
	defer func() {
		clean, done := context.WithTimeout(context.Background(), time.Minute)
		defer done()
		_, err := c.ContainerRemove(clean, x.ID, client.ContainerRemoveOptions{})
		check(err)
	}()
	for _, name := range []string{"aries-bridge", "aries-guest"} {
		b, err := os.ReadFile("bin/" + name)
		check(err)
		file, err := c.CopyFromContainer(ctx, x.ID, client.CopyFromContainerOptions{SourcePath: "/usr/local/bin/" + name})
		check(err)
		check(errors.Join(packaged(file.Content, name, b), file.Content.Close()))
	}
}
func main() {
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	c, err := client.New(client.WithHost("unix:///var/run/docker.sock"))
	check(err)
	defer c.Close()
	if len(os.Args) == 2 && os.Args[1] == "inventory" {
		images, err := c.ImageList(ctx, client.ImageListOptions{All: true})
		check(err)
		for _, x := range images.Items {
			fmt.Println("image", x.ID, x.RepoTags, x.RepoDigests)
		}
		pods, err := c.ContainerList(ctx, client.ContainerListOptions{All: true})
		check(err)
		for _, x := range pods.Items {
			fmt.Println("container", x.ID, x.Names, x.State)
		}
		nets, err := c.NetworkList(ctx, client.NetworkListOptions{})
		check(err)
		for _, x := range nets.Items {
			fmt.Println("network", x.ID, x.Name)
		}
		return
	}
	if len(os.Args) != 3 {
		panic("inventory | build RUN | remove RUN | pull IMAGE | save IMAGE | untag IMAGE (owned only)")
	}
	action, arg := os.Args[1], os.Args[2]
	inspect := func(ref string) string {
		x, err := c.ImageInspect(ctx, ref)
		check(err)
		fmt.Println(ref, x.ID, x.RepoDigests, x.Os, x.Architecture)
		if x.Os != "linux" || x.Architecture != "amd64" {
			panic("platform")
		}
		return x.ID
	}
	save := func(ref, file string) {
		inspect(ref)
		check(saveArchive(ctx, c, ref, file))
	}
	remove := func(ref string) { _, err := c.ImageRemove(ctx, ref, client.ImageRemoveOptions{}); check(err) }
	switch action {
	case "pull":
		check(docker.PullImages(ctx, "", []string{arg}))
		inspect(arg)
		return
	case "save":
		save(arg, "image.tar")
		return
	case "untag":
		remove(arg)
		return
	}
	if !regexp.MustCompile(`^b7-[a-z0-9-]+$`).MatchString(arg) {
		panic("invalid run name")
	}
	images := map[string]string{"bridge": "docker.io/library/aries-bridge:" + arg, "sandbox": "docker.io/library/aries-debian:" + arg, "nonroot": nonrootImage + arg}
	if action == "remove" {
		for name, ref := range images {
			fmt.Println("remove", name)
			remove(ref)
		}
		return
	}
	if action != "build" {
		panic("unknown command")
	}
	for _, ref := range images {
		if _, err := c.ImageInspect(ctx, ref); !errdefs.IsNotFound(err) {
			panic(fmt.Sprintf("tag not confirmed free %s: %v", ref, err))
		}
	}
	recipe, err := os.ReadFile("Dockerfile.bridge")
	check(err)
	check(docker.PullImages(ctx, "", []string{base, debian}))
	inspect(base)
	inspect(debian)
	check(docker.BuildBridgeImage(ctx, "", images["bridge"], string(recipe), "bin/aries-bridge", map[string]string{"BASE_IMAGE": base}))
	verify(ctx, c, images["bridge"])
	_, err = c.ImageTag(ctx, client.ImageTagOptions{Source: debian, Target: images["sandbox"]})
	check(err)
	archive, err := nonrootArchive(images["sandbox"])
	check(err)
	result, err := c.ImageBuild(ctx, bytes.NewReader(archive), client.ImageBuildOptions{Tags: []string{images["nonroot"]}, Dockerfile: dockerfile, Remove: true, ForceRemove: true})
	check(err)
	streamErr := buildError(result.Body)
	check(errors.Join(streamErr, result.Body.Close()))
	built, err := c.ImageInspect(ctx, images["nonroot"])
	check(err)
	if built.Config == nil || built.Config.User != nonrootUser {
		panic(fmt.Sprintf("image user is not %s", nonrootUser))
	}
	fmt.Println(images["nonroot"], built.ID, "user", built.Config.User)
	for name, file := range map[string]string{"bridge": "bridge.tar", "sandbox": "sandbox.tar", "nonroot": "nonroot.tar"} {
		save(images[name], file)
	}
}
