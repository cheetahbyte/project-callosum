package main

import (
	"context"
	"crypto/sha256"
	"debug/buildinfo"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/hosted"
)

type installedRuntime struct {
	path      string
	original  os.FileInfo
	digest    [sha256.Size]byte
	candidate os.FileInfo
	changed   bool
}

func runningImage() *installedRuntime {
	path, err := os.Executable()
	if err != nil || !filepath.IsAbs(path) {
		return nil
	}
	f, err := os.Open(path) //nolint:gosec // G304: path comes directly from os.Executable.
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	original, err := f.Stat()
	if err != nil {
		return nil
	}
	digest, err := runtimeDigest(f)
	if err != nil {
		return nil
	}
	return &installedRuntime{path: path, original: original, digest: digest}
}

func runtimeDigest(f *os.File) ([sha256.Size]byte, error) {
	hash := sha256.New()
	_, err := io.Copy(hash, f)
	return [sha256.Size]byte(hash.Sum(nil)), err
}

func (img *installedRuntime) replaced() bool {
	if img == nil {
		return false
	}
	info, err := os.Lstat(img.path)
	if err != nil || !info.Mode().IsRegular() || os.SameFile(info, img.original) || info.Mode().Perm()&0111 == 0 || info.Mode().Perm()&0022 != 0 {
		return false
	}
	if img.candidate != nil && os.SameFile(info, img.candidate) && info.Size() == img.candidate.Size() && info.ModTime().Equal(img.candidate.ModTime()) && info.Mode() == img.candidate.Mode() {
		return img.changed
	}
	img.candidate = info
	img.changed = img.validReplacement(info)
	return img.changed
}

func (img *installedRuntime) validReplacement(info os.FileInfo) bool {
	before, ok := img.original.Sys().(*syscall.Stat_t)
	now, valid := info.Sys().(*syscall.Stat_t)
	if !ok || !valid || now.Uid != before.Uid {
		return false
	}
	f, err := os.Open(img.path)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return false
	}
	build, err := buildinfo.Read(f)
	if err != nil || build.Path != "github.com/cheetahbyte/project-callosum/cmd/callosum" {
		return false
	}
	var platform, arch string
	for _, s := range build.Settings {
		switch s.Key {
		case "GOOS":
			platform = s.Value
		case "GOARCH":
			arch = s.Value
		}
	}
	if platform != runtime.GOOS || arch != runtime.GOARCH {
		return false
	}
	digest, err := runtimeDigest(f)
	return err == nil && digest != img.digest
}

func (img *installedRuntime) wait(ctx context.Context, h *hosted.Host, served <-chan error, stop context.CancelFunc) (bool, error) {
	tick := time.NewTicker(3 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return false, <-served
		case err := <-served:
			return false, err
		case <-tick.C:
			if h.PrepareUpdate(img.replaced()) {
				stop()
				return true, <-served
			}
		}
	}
}
