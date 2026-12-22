package main

import (
	"context"
	"io"

	"github.com/cheetahbyte/project-callosum/internal/desktop"
)

// readScreenshot writes the PNG one operation took in exactly runID.
func readScreenshot(runID, operationID string, out, errOut io.Writer) int {
	data, err := desktop.ReadEvidence(dataDir(), runID, operationID)
	return writeScreenshot(data, err, out, errOut)
}

// screenshot does the same for a run of an assistant on a paired host.
func (h hostedAssistants) screenshot(assistant, runID, operationID string) int {
	ctx, cancel := context.WithTimeout(context.Background(), hostTransferTimeout)
	defer cancel()
	data, err := h.c.AssistantScreenshot(ctx, assistant, runID, operationID)
	if err != nil {
		return h.failed(err)
	}
	return writeScreenshot(data, nil, h.out, h.errOut)
}

func writeScreenshot(data []byte, err error, out, errOut io.Writer) int {
	if err == nil {
		if _, writeErr := out.Write(data); writeErr != nil {
			err = errWrite
		}
	}
	return shown(err, errOut)
}
