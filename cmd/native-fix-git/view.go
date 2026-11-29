package main

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"io"
	"io/fs"
	"path"
	"strings"
)

type viewKey struct{ branch, generation, caller, path string }
type immutableFile struct {
	key  viewKey
	data []byte
	stat info
}

// A trusted snapshot inspector supplies the canonical no-link path, regular file
// mode, digest, caller authorization and enforced absence of observable read
// effects. No such inspector is qualified for fix-git.
func validatedFile(key viewKey, mode fs.FileMode, data []byte, digest [32]byte, qualified bool) (*immutableFile, error) {
	if !qualified || key.branch == "" || key.generation == "" || key.caller == "" || !path.IsAbs(key.path) || path.Clean(key.path) != key.path || strings.ContainsRune(key.path, 0) || !mode.IsRegular() || mode.Perm()&0444 == 0 || sha256.Sum256(data) != digest {
		return nil, errors.New("unqualified snapshot file")
	}
	return &immutableFile{key, bytes.Clone(data), info{path.Base(key.path), int64(len(data)), mode}}, nil
}

func (v *immutableFile) open(key viewKey) (io.ReadCloser, fs.FileInfo, bool) {
	if v == nil || v.key != key {
		return nil, nil, false
	}
	return io.NopCloser(bytes.NewReader(v.data)), v.stat, true
}
