package hosted

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/attachment"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

const (
	// maxUpload bounds a message with its files and their part headers.
	maxUpload = attachment.MaxFiles*attachment.MaxBytes + 2*maxBody
	// uploadTimeout bounds receiving one; bodyReadTimeout bounds each stall.
	uploadTimeout = 10 * time.Minute
	// maxUploading is how many are received at once; others wait.
	maxUploading  = 2
	downloadChunk = 64 << 10
)

var (
	refusedUpload     = &refusal{status: http.StatusBadRequest, code: wire.CodeInvalidRequest, message: "the request body is not a valid message with files; nothing was started or sent"}
	refusedAttachment = &refusal{status: http.StatusNotFound, code: wire.CodeUnknownAttachment, message: "the host has no intact saved file at that place of the chat"}
)

// upload is the files of one message as received from a client, held in a
// private temporary directory until the runtime has read them.
type upload struct {
	dir   string
	paths []string // chosen by this host, never by the client
	ids   []string // name and content of each file, the same for a resend
}

func (u *upload) discard() { _ = os.RemoveAll(u.dir) } // best effort: a temporary directory

// isUpload reports whether req carries files, with the boundary of its parts.
func isUpload(req *http.Request) (boundary string, ok bool) {
	kind, params, err := mime.ParseMediaType(req.Header.Get("Content-Type"))
	return params["boundary"], err == nil && kind == wire.ContentUpload
}

// receive reads a message with files (see wire.AssistantChatRequest). The
// caller discards the upload it returns.
func (h *Host) receive(w http.ResponseWriter, req *http.Request, boundary string, input *wire.AssistantChatRequest) (*upload, *refusal) {
	select {
	case h.uploading <- struct{}{}:
		defer func() { <-h.uploading }()
	case <-req.Context().Done():
		return nil, refusedUpload
	case <-h.base.Done():
		return nil, &refusal{status: http.StatusServiceUnavailable, code: wire.CodeShuttingDown, message: "the host is shutting down"}
	}
	rc := http.NewResponseController(w)
	defer func() { _ = rc.SetReadDeadline(time.Time{}) }() // best effort: the connection may be reused
	body := &steadyReader{r: http.MaxBytesReader(w, req.Body, maxUpload), rc: rc, end: time.Now().Add(uploadTimeout)}
	parts := multipart.NewReader(body, boundary)

	first, err := parts.NextPart()
	if err != nil || first.FormName() != wire.UploadRequest {
		return nil, &refusal{status: http.StatusBadRequest, code: wire.CodeInvalidRequest, message: "the first part of the body must be the request"}
	}
	if msg := decodeObject(http.MaxBytesReader(w, first, maxBody), input, "assistant chat request"); msg != "" {
		return nil, &refusal{status: http.StatusBadRequest, code: wire.CodeInvalidRequest, message: msg}
	}
	dir, err := os.MkdirTemp("", "callosum-upload-")
	if err != nil {
		return nil, uploadRefusal(err)
	}
	u := &upload{dir: dir}
	if err = u.fill(parts); err == nil {
		// Read to the end, so that the server notices when the client leaves.
		_, err = io.Copy(io.Discard, body)
	}
	if err != nil {
		u.discard()
		return nil, uploadRefusal(err)
	}
	return u, nil
}

// uploadError is a refusal whose text is safe to show.
type uploadError struct{ message string }

func (e *uploadError) Error() string { return e.message }

func uploadRefusal(err error) *refusal {
	if ue, ok := errors.AsType[*uploadError](err); ok {
		return &refusal{status: http.StatusBadRequest, code: wire.CodeInvalidRequest, message: ue.message + "; nothing was started or sent"}
	}
	if _, ok := errors.AsType[*fs.PathError](err); ok {
		return &refusal{status: http.StatusInternalServerError, code: wire.CodeInternal, message: "the host could not store the files; nothing was started or sent"}
	}
	return refusedUpload
}

func (u *upload) fill(parts *multipart.Reader) error {
	for {
		part, err := parts.NextPart()
		switch {
		case errors.Is(err, io.EOF) && len(u.paths) == 0:
			return &uploadError{"the message has no file part"}
		case errors.Is(err, io.EOF):
			return nil
		case err != nil:
			return err
		case part.FormName() != wire.UploadFile || part.FileName() == "":
			return errors.New("unknown part")
		case len(u.paths) == attachment.MaxFiles:
			return &uploadError{fmt.Sprintf("a message takes at most %d attachments", attachment.MaxFiles)}
		}
		if err = u.add(attachment.CleanName(part.FileName()), part); err != nil {
			return err
		}
	}
}

// add stores one file under its clean name, in a directory of its own.
func (u *upload) add(name string, content io.Reader) (err error) {
	dir := filepath.Join(u.dir, strconv.Itoa(len(u.paths)))
	if err = os.Mkdir(dir, 0o700); err != nil {
		return err
	}
	path := filepath.Join(dir, name)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // G304: a new file under a directory this host just made; name is one clean path element
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	sum := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, sum), io.LimitReader(content, attachment.MaxBytes+1))
	if err != nil {
		return err
	}
	if n > attachment.MaxBytes {
		return &uploadError{(&attachment.Error{Name: name, Reason: attachment.TooLarge}).Error()}
	}
	u.paths = append(u.paths, path)
	u.ids = append(u.ids, hex.EncodeToString(sum.Sum(nil))+" "+name)
	return nil
}

// steadyReader ends a body that stalls or takes too long as a whole.
type steadyReader struct {
	r   io.Reader
	rc  *http.ResponseController
	end time.Time
}

func (s *steadyReader) Read(p []byte) (int, error) {
	deadline := time.Now().Add(bodyReadTimeout)
	if deadline.After(s.end) {
		deadline = s.end
	}
	if err := s.rc.SetReadDeadline(deadline); err != nil {
		return 0, err
	}
	return s.r.Read(p)
}

// handleAssistantAttachment sends one saved file of a main chat turn. The
// client names the turn and a position, never a path.
func (h *Host) handleAssistantAttachment(w http.ResponseWriter, req *http.Request) {
	index, err := strconv.Atoi(req.PathValue("index"))
	if err != nil {
		h.writeError(w, http.StatusBadRequest, wire.CodeInvalidRequest, "the attachment index must be a number")
		return
	}
	data, err := h.opts.Runtime.ReadAssistantChatAttachment(req.Context(), req.PathValue("id"), req.PathValue("run"), index)
	if err != nil {
		ref := &refusal{status: http.StatusInternalServerError, code: wire.CodeInternal, message: "the host could not read the attachment"}
		switch {
		case errors.Is(err, runtime.ErrAssistantNotFound), errors.Is(err, runtime.ErrAssistantArchived):
			ref = refusedAssistant
		case errors.Is(err, runtime.ErrAttachmentNotFound):
			ref = refusedAttachment
		}
		h.writeError(w, ref.status, ref.code, ref.message)
		return
	}
	w.Header().Set("Content-Type", wire.ContentBytes)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	h.writeBytes(req.Context(), w, data)
}

// writeBytes writes data while the client keeps reading and may read. A
// client that receives less than Content-Length sees the response fail.
func (h *Host) writeBytes(ctx context.Context, w http.ResponseWriter, data []byte) {
	rc := http.NewResponseController(w)
	defer func() { _ = rc.SetWriteDeadline(time.Time{}) }() // best effort: the connection may be reused
	for len(data) > 0 && ctx.Err() == nil {
		n := min(len(data), downloadChunk)
		if rc.SetWriteDeadline(time.Now().Add(h.opts.WriteTimeout)) != nil {
			return
		}
		if _, err := w.Write(data[:n]); err != nil {
			return
		}
		data = data[n:]
	}
}
