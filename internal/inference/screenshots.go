package inference

import (
	"strconv"
	"strings"

	"github.com/cheetahbyte/soma/pkg/soma"
)

const (
	maxScreenshots = 8

	screenshotBlob    = "screenshot:"
	screenshotOmitted = "[Callosum: this older screenshot was omitted to save context. Take a new one to see the current state.]"
)

// screenshots holds the screenshots in a run's context, in memory only, by
// blob name. The zero value is ready to use.
type screenshots struct {
	n    int
	data map[string][]byte
}

func (s *screenshots) add(png []byte) soma.Block {
	if s.data == nil {
		s.data = map[string][]byte{}
	}
	s.n++
	name := screenshotBlob + strconv.Itoa(s.n)
	s.data[name] = png
	return soma.Block{Type: soma.BlockImage, MIME: "image/png", Blob: name}
}

func (s *screenshots) load(name string) ([]byte, error) {
	if png, ok := s.data[name]; ok {
		return png, nil
	}
	return loadBlob(name)
}

func (s *screenshots) trim(msgs []soma.Message) {
	drop := len(s.data) - maxScreenshots/2
	if len(s.data) <= maxScreenshots {
		return
	}
	for _, m := range msgs {
		for i, b := range m.Blocks {
			if drop == 0 {
				return
			}
			if b.Type != soma.BlockImage || !strings.HasPrefix(b.Blob, screenshotBlob) {
				continue
			}
			delete(s.data, b.Blob)
			m.Blocks[i] = soma.Block{Type: soma.BlockText, Text: screenshotOmitted}
			drop--
		}
	}
}
