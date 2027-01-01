package tui

import (
	"fmt"
	"strings"

	"github.com/cheetahbyte/axon/internal/attach"
	"github.com/cheetahbyte/axon/internal/core"
)

// ErrTooManyImages is returned by AddAttachment when the editor is full.
var ErrTooManyImages = fmt.Errorf("at most %d images per message", attach.MaxCount)

// AddAttachment attaches img to the message being edited.
func (e *Editor) AddAttachment(img core.Image) error {
	if len(e.atts) >= attach.MaxCount {
		return ErrTooManyImages
	}
	start := e.cur
	marker := imageLabel(len(e.atts) + 1)
	e.insert(marker)
	e.atts = append(e.atts, img)
	e.markers = append(e.markers, imageMarker{start, start + len(marker)})
	return nil
}

// HasAttachments reports whether any image is attached.
func (e *Editor) HasAttachments() bool { return len(e.atts) > 0 }

// ClearAttachments drops every attached image.
func (e *Editor) ClearAttachments() {
	for len(e.markers) > 0 {
		m := e.markers[len(e.markers)-1]
		cur := e.cur
		e.delete(m.start, m.end)
		if cur >= m.end {
			e.cur = cur - (m.end - m.start)
		} else if cur <= m.start {
			e.cur = cur
		}
	}
	e.atts = nil
	draft := Editor{buf: e.draft, markers: e.draftMarkers}
	e.draft = draft.textWithoutMarkers()
	e.draftAtts, e.draftMarkers = nil, nil
}

// TakeAttachments returns the attached images and detaches them.
func (e *Editor) TakeAttachments() []core.Image {
	out := e.atts
	e.ClearAttachments()
	return out
}

// imageMarker identifies an inserted attachment, not a user-typed lookalike.
// Entries have the same order as atts; their positions need not be sorted.
type imageMarker struct{ start, end int }

func imageLabel(n int) string { return (core.Image{}).Chip(n) }

func (e *Editor) snapCursor(pos int) int {
	for _, m := range e.markers {
		if pos > m.start && pos < m.end {
			return m.start
		}
	}
	return pos
}

func (e *Editor) textWithoutMarkers() string {
	s := e.buf
	// Remove rightmost first, since attachments can be inserted in any order.
	for pos := len(s); pos > 0; {
		start, end := -1, 0
		for _, m := range e.markers {
			if m.start < pos && m.start > start {
				start, end = m.start, m.end
			}
		}
		if start < 0 {
			break
		}
		s = s[:start] + s[end:]
		pos = start
	}
	return s
}

func (e *Editor) renumberMarkers() {
	for i := range e.markers {
		m := e.markers[i]
		label := imageLabel(i + 1)
		delta := len(label) - (m.end - m.start)
		e.buf = e.buf[:m.start] + label + e.buf[m.end:]
		for j := range e.markers {
			if e.markers[j].start >= m.end {
				e.markers[j].start += delta
				e.markers[j].end += delta
			}
		}
		e.markers[i].end = m.start + len(label)
		if e.cur >= m.end {
			e.cur += delta
		}
	}
}

// replaceText retains markers across completion and external-editor changes.
// The unchanged prefix/suffix retain identity; only already attached markers
// may be matched in the replaced span.
func (e *Editor) replaceText(s string) { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	if len(e.markers) == 0 {
		e.buf = s
		return
	}
	prefix := 0
	for prefix < len(e.buf) && prefix < len(s) && e.buf[prefix] == s[prefix] {
		prefix++
	}
	suffix := 0
	for suffix < len(e.buf)-prefix && suffix < len(s)-prefix && e.buf[len(e.buf)-1-suffix] == s[len(s)-1-suffix] {
		suffix++
	}
	var markers []imageMarker
	var imgs []core.Image
	for i, m := range e.markers {
		pos := -1
		switch {
		case m.end <= prefix:
			pos = m.start
		case m.start >= len(e.buf)-suffix:
			pos = m.start + len(s) - len(e.buf)
		default:
			label := e.buf[m.start:m.end]
			// Match the same occurrence, not an earlier user-typed lookalike.
			rank := strings.Count(e.buf[:m.start], label)
			off := 0
			for n := 0; n <= rank; n++ {
				j := strings.Index(s[off:], label)
				if j < 0 {
					break
				}
				j += off
				if n == rank {
					pos = j
				}
				off = j + len(label)
			}
		}
		if pos >= 0 {
			markers = append(markers, imageMarker{pos, pos + m.end - m.start})
			imgs = append(imgs, e.atts[i])
		}
	}
	e.buf, e.markers, e.atts = s, markers, imgs
	e.cur = min(e.cur, len(s))
	e.renumberMarkers()
}

// RestoreAttachments restores queued text and its images. Old queues without
// markers get their missing markers appended. Numbering follows image order.
func (e *Editor) RestoreAttachments(text string, imgs []core.Image) {
	imgs = imgs[:min(len(imgs), attach.MaxCount)]
	text = attach.WithImageMarkers(text, len(imgs))
	e.buf, e.cur, e.browse = text, len(text), -1
	e.atts, e.markers = nil, nil
	e.draft, e.draftAtts, e.draftMarkers = "", nil, nil
	for i, img := range imgs {
		label := imageLabel(i + 1)
		pos := strings.Index(text, label)
		e.atts = append(e.atts, img)
		e.markers = append(e.markers, imageMarker{pos, pos + len(label)})
	}
	e.cur = len(e.buf)
	e.renumberMarkers()
}

// UserBlockChips is UserBlock with inline image labels.
func UserBlockChips(text string, chips []string, width int, shade string) []string {
	return UserBlockRefs(text, chips, width, shade, nil)
}

// UserBlockRefs is UserBlockChips with the @path references of the text that
// exist drawn in the accent color; a nil exists marks none.
func UserBlockRefs(text string, chips []string, width int, shade string, exists func(string) bool) []string {
	clean := Sanitize(attach.WithImageMarkers(text, len(chips)))
	if exists != nil {
		clean = MarkAtRefs(clean, exists)
	}
	return userRows(textRows(clean, width), width, shade)
}

// Attachments returns the attached images.
func (e *Editor) Attachments() []core.Image { return e.atts }
