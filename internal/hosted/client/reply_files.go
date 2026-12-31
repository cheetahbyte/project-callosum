package client

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"

	"github.com/cheetahbyte/project-callosum/internal/attachment"
	"github.com/cheetahbyte/project-callosum/internal/hosted/transport"
)

// ReplyFile returns the content of a file an agent attached to its reply, by
// its zero-based index in runtime.TurnItem.Outputs of that run.
func (c *Client) ReplyFile(ctx context.Context, conversationID, runID string, index int) ([]byte, error) {
	switch {
	case conversationID == "":
		return nil, errors.New("empty conversation ID")
	case runID == "":
		return nil, errors.New("empty run ID")
	case index < 0:
		return nil, errors.New("negative reply file index")
	}
	path := "/v1/threads/" + url.PathEscape(conversationID) + "/runs/" + url.PathEscape(runID) + "/files/" + strconv.Itoa(index)
	resp, err := c.Send(ctx, http.MethodGet, path, nil, "")
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, transport.DecodeError(resp)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, attachment.MaxBytes+1))
	switch {
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case err != nil:
		return nil, fmt.Errorf("read reply file: %w", err)
	case len(data) > attachment.MaxBytes:
		return nil, errors.New("the host sent an oversized reply file")
	}
	return data, nil
}
