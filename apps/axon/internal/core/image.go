package core

import "fmt"

// Image is an image waiting to be sent. Width and Height are zero when the
// header could not be read.
type Image struct {
	Name          string
	MIME          string
	Ext           string
	Data          []byte
	Width, Height int
}

// Chip is the inline label for image n (counted from 1).
func (i Image) Chip(n int) string { return fmt.Sprintf("[Image #%d]", n) }
