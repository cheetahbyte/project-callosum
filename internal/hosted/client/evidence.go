package client

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"

	"github.com/cheetahbyte/project-callosum/internal/desktop"
	"github.com/cheetahbyte/project-callosum/internal/hosted/transport"
)

// AssistantScreenshots lists the screenshots one run took on paired Computers:
// a turn of the assistant's main chat or of project work that chat started.
func (c *Client) AssistantScreenshots(ctx context.Context, assistantID, runID string) (desktop.EvidenceView, error) {
	var view desktop.EvidenceView
	path, err := screenshotsPath(assistantID, runID)
	if err != nil {
		return view, err
	}
	if err = c.Call(ctx, http.MethodGet, path, nil, &view); err == nil && view.RunID != runID {
		return desktop.EvidenceView{}, errors.New("the host sent the screenshots of another run")
	}
	return view, err
}

// AssistantScreenshot returns the PNG one operation took in that run.
func (c *Client) AssistantScreenshot(ctx context.Context, assistantID, runID, operationID string) ([]byte, error) {
	path, err := screenshotsPath(assistantID, runID)
	if err != nil {
		return nil, err
	}
	if operationID == "" {
		return nil, errors.New("empty operation ID")
	}
	resp, err := c.Send(ctx, http.MethodGet, path+"/"+url.PathEscape(operationID), nil, "")
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, transport.DecodeError(resp)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, desktop.MaxScreenshot+1))
	switch {
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case err != nil:
		return nil, fmt.Errorf("read screenshot: %w", err)
	case len(data) > desktop.MaxScreenshot:
		return nil, errors.New("the host sent an oversized screenshot")
	}
	return data, nil
}

func screenshotsPath(assistantID, runID string) (string, error) {
	if runID == "" {
		return "", errors.New("empty run ID")
	}
	return assistantPath(assistantID, "/runs/"+url.PathEscape(runID)+"/screenshots")
}
