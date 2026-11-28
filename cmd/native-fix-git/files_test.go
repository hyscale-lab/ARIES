package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
)

func TestFileProtocol(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "new", "file")
	run := func(op, p string, b []byte) ([]byte, error) {
		c := exec.Command("python3", "-c", fileProgram, op, p, strconv.Itoa(len(b)))
		c.Stdin = bytes.NewReader(b)
		return c.Output()
	}
	if b, e := run("write", path, []byte{0, 255}); e != nil || string(b) != "1\n" {
		t.Fatal(b, e)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	if b, e := run("write", link, []byte{255, 0, '\n'}); e != nil || string(b) != "0\n" {
		t.Fatal(b, e)
	}
	if b, e := run("open", path, nil); e != nil || !bytes.Equal(b, []byte("33188 3\n\xff\x00\n")) {
		t.Fatal(b, e)
	}
	if b, e := run("stat", dir+"/missing", nil); e == nil || len(b) != 0 {
		t.Fatal(b, e)
	}
}
