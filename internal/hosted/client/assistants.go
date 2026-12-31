package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strconv"

	"github.com/cheetahbyte/project-callosum/internal/attachment"
	"github.com/cheetahbyte/project-callosum/internal/hosted/transport"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

// ErrNoAttachments reports a host that takes no files with a message.
var ErrNoAttachments = errors.New("the host does not take attachments")

// Assistants lists the active assistants of a durable host.
func (c *Client) Assistants(ctx context.Context) (runtime.AssistantsView, error) {
	var view runtime.AssistantsView
	err := c.Call(ctx, http.MethodGet, "/v1/assistants", nil, &view)
	return view, err
}

// AssistantChat returns the saved transcript of an assistant's main chat.
func (c *Client) AssistantChat(ctx context.Context, assistantID string) (runtime.ConversationView, error) {
	var view runtime.ConversationView
	path, err := assistantPath(assistantID, "/chat")
	if err != nil {
		return view, err
	}
	err = c.Call(ctx, http.MethodGet, path, nil, &view)
	return view, err
}

// SendAssistantChat starts a turn in an assistant's main chat. Like Start it
// never retries; resending the same request resolves uncertain acceptance.
// Follow the returned run. Files are sent along with the message; a host that
// does not take any is ErrNoAttachments, one that takes no skill ErrNoSkills;
// neither is sent the message.
func (c *Client) SendAssistantChat(ctx context.Context, assistantID string, req wire.AssistantChatRequest, files ...attachment.Item) (wire.StartResponse, error) {
	path, err := assistantPath(assistantID, "/chat")
	if err != nil {
		return wire.StartResponse{}, err
	}
	var resp wire.StartResponse
	if req.Skill != "" || len(files) > 0 {
		info, hostErr := c.Host(ctx)
		switch {
		case hostErr != nil:
			return resp, hostErr
		case req.Skill != "" && !info.Skills:
			return resp, ErrNoSkills
		case len(files) > 0 && !info.Attachments:
			return resp, ErrNoAttachments
		}
	}
	if len(files) == 0 {
		return c.Submit(ctx, path, req)
	}
	body, contentType, err := uploadBody(req, files)
	if err != nil {
		return resp, fmt.Errorf("encode upload: %w", err)
	}
	err = c.Exchange(ctx, http.MethodPost, path, body, contentType, &resp)
	return resp, err
}

// uploadBody encodes a message with files without copying their content.
func uploadBody(req wire.AssistantChatRequest, files []attachment.Item) (io.Reader, string, error) {
	var head bytes.Buffer
	var body []io.Reader
	form := multipart.NewWriter(&head)
	flush := func() {
		body = append(body, bytes.NewReader(bytes.Clone(head.Bytes())))
		head.Reset()
	}
	w, err := form.CreateFormField(wire.UploadRequest)
	if err == nil {
		err = json.NewEncoder(w).Encode(req)
	}
	if err != nil {
		return nil, "", err
	}
	for _, f := range files {
		if _, err = form.CreateFormFile(wire.UploadFile, f.Name); err != nil {
			return nil, "", err
		}
		flush()
		body = append(body, bytes.NewReader(f.Data()))
	}
	if err = form.Close(); err != nil {
		return nil, "", err
	}
	flush()
	return io.MultiReader(body...), form.FormDataContentType(), nil
}

// AssistantAttachment returns the content of a file sent with a turn of an
// assistant's main chat, by its zero-based index in that turn.
func (c *Client) AssistantAttachment(ctx context.Context, assistantID, runID string, index int) ([]byte, error) {
	if runID == "" {
		return nil, errors.New("empty run ID")
	}
	path, err := assistantPath(assistantID, "/chat/"+url.PathEscape(runID)+"/attachments/"+strconv.Itoa(index))
	if err != nil {
		return nil, err
	}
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
		return nil, fmt.Errorf("read attachment: %w", err)
	case len(data) > attachment.MaxBytes:
		return nil, errors.New("the host sent an oversized attachment")
	}
	return data, nil
}

// StopAssistantChat cancels the current turn of an assistant's main chat
// and returns the turns it stopped: none when the chat was idle.
func (c *Client) StopAssistantChat(ctx context.Context, assistantID string) ([]wire.Snapshot, error) {
	path, err := assistantPath(assistantID, "/stop")
	if err != nil {
		return nil, err
	}
	var resp wire.RunsResponse
	err = c.Call(ctx, http.MethodPost, path, nil, &resp)
	return resp.Runs, err
}

func assistantPath(id, suffix string) (string, error) {
	if id == "" {
		return "", errors.New("empty assistant ID")
	}
	return "/v1/assistants/" + url.PathEscape(id) + suffix, nil
}
