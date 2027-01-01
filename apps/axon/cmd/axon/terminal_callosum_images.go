package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/cheetahbyte/axon/internal/attach"
	"github.com/cheetahbyte/axon/internal/core"
)

const callosumImageBytes = 5 << 20

type callosumImages struct {
	images []core.Image
	dir    string
	paths  []string
}

func (s *callosumSession) checkImagesLocked(images []core.Image) error {
	if len(images) == 0 {
		return nil
	}
	if !s.c.Host().Attachments {
		return errors.New("the running Callosum host does not take images; update callosum and restart its host; nothing was sent")
	}
	if len(images) > attach.MaxCount {
		return fmt.Errorf("at most %d images per message; nothing was sent", attach.MaxCount)
	}
	if detail, known := s.details[s.state.Model]; known && !detail.Images {
		return fmt.Errorf("%s does not take images; choose another model with /model or remove them; nothing was sent", s.state.Model)
	}
	for i, img := range images {
		if len(img.Data) > callosumImageBytes {
			return fmt.Errorf("%s is larger than %d MB, so the model would not see it; attach a smaller image; nothing was sent", img.Chip(i+1), callosumImageBytes>>20)
		}
	}
	return nil
}

func writeCallosumImages(images []core.Image) (callosumImages, error) {
	if len(images) == 0 {
		return callosumImages{}, nil
	}
	dir, err := os.MkdirTemp("", "axon-images-")
	if err != nil {
		return callosumImages{}, fmt.Errorf("store the images for the host; nothing was sent: %w", err)
	}
	out := callosumImages{images: images, dir: dir}
	if out.dir, err = filepath.Abs(dir); err != nil {
		_ = os.RemoveAll(dir)
		return callosumImages{}, fmt.Errorf("store the images for the host; nothing was sent: %w", err)
	}
	for i, img := range images {
		path := filepath.Join(out.dir, fmt.Sprintf("image-%d%s", i+1, img.Ext))
		if err := os.WriteFile(path, img.Data, 0o600); err != nil {
			out.remove()
			return callosumImages{}, fmt.Errorf("store the images for the host; nothing was sent: %w", err)
		}
		out.paths = append(out.paths, path)
	}
	return out, nil
}

func (i callosumImages) same(images []core.Image) bool {
	return slices.EqualFunc(i.images, images, func(a, b core.Image) bool { return bytes.Equal(a.Data, b.Data) })
}

func (i callosumImages) remove() {
	if i.dir != "" {
		_ = os.RemoveAll(i.dir)
	}
}
