package rpc

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/cheetahbyte/axon/internal/core"
)

const (
	maxInputFrame = 64 << 20
	maxRequestID  = 1<<53 - 1
	frameMessage  = "Expected one complete UTF-8 JSON object per line."
)

type request struct {
	ID     int64
	Method string
	Params json.RawMessage
}

type protocolError struct {
	Code              string `json:"code"`
	Message           string `json:"message"`
	Reason            string `json:"reason,omitempty"`
	SupportedVersions []int  `json:"supported_versions,omitempty"`
	Fatal             bool   `json:"-"`
}

type response struct {
	ID     *int64         `json:"id"`
	Result interface{}    `json:"result,omitempty"`
	Error  *protocolError `json:"error,omitempty"`
}

func replyResult(id int64, result interface{}) response {
	if result == nil {
		result = struct{}{}
	}
	return response{ID: optionalID(id), Result: result}
}

func replyError(id int64, err *protocolError) response {
	return response{ID: optionalID(id), Error: err}
}

func optionalID(id int64) *int64 {
	if id == 0 {
		return nil
	}
	return &id
}

func optionalString(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func readRequest(r *bufio.Reader, lastID int64) (request, *protocolError, error) {
	var line []byte
	for {
		fragment, err := r.ReadSlice('\n')
		switch err {
		case nil:
			fragment = fragment[:len(fragment)-1]
		case bufio.ErrBufferFull:
		case io.EOF:
			if len(line) == 0 && len(fragment) == 0 {
				return request{}, nil, io.EOF
			}
			return request{}, invalidFrame(frameMessage), nil
		default:
			return request{}, nil, err
		}
		if len(fragment) > maxInputFrame-len(line) {
			return request{}, invalidFrame("Input frame exceeds 64 MiB."), nil
		}
		if err == nil {
			if line == nil {
				return decodeRequest(fragment, lastID)
			}
			return decodeRequest(append(line, fragment...), lastID)
		}
		line = append(line, fragment...)
	}
}

func invalidFrame(message string) *protocolError {
	return &protocolError{Code: "invalid_frame", Message: message, Fatal: true}
}

func decodeRequest(line []byte, lastID int64) (request, *protocolError, error) {
	var req request
	if trimmed := bytes.TrimLeft(line, " \t\r"); len(trimmed) == 0 || trimmed[0] != '{' {
		return req, invalidFrame(frameMessage), nil
	}
	var fields map[string]jsontext.Value
	if err := jsonv2.Unmarshal(line, &fields); err != nil {
		if errors.Is(err, jsontext.ErrDuplicateName) {
			req.ID = uniqueFrameID(line, lastID)
			return req, invalidFrame("Input objects must not contain duplicate keys."), nil
		}
		return req, invalidFrame(frameMessage), nil
	}
	req.ID = newRequestID(fields["id"], lastID)
	if req.ID == 0 {
		return req, &protocolError{Code: "invalid_request", Message: "Expected a new, increasing positive integer request ID no larger than 2^53 - 1."}, nil
	}
	if json.Unmarshal(fields["method"], &req.Method) != nil || req.Method == "" || len(fields) != 3 || fields["params"] == nil {
		return req, &protocolError{Code: "invalid_request", Message: "Expected exactly id, method (a nonempty string), and params."}, nil
	}
	req.Params = json.RawMessage(fields["params"])
	return req, nil, nil
}

func newRequestID(raw []byte, lastID int64) int64 {
	id, err := strconv.ParseInt(string(raw), 10, 64)
	if err != nil || id <= lastID || id <= 0 || id > maxRequestID {
		return 0
	}
	return id
}

// A duplicate outside id need not discard an otherwise unambiguous correlation.
func uniqueFrameID(line []byte, lastID int64) int64 {
	d := jsontext.NewDecoder(bytes.NewReader(line), jsontext.AllowDuplicateNames(true))
	if _, err := d.ReadToken(); err != nil {
		return 0
	}
	var id int64
	found := false
	for d.PeekKind() == '"' {
		key, err := d.ReadToken()
		if err != nil {
			return 0
		}
		if key.String() != "id" {
			if d.SkipValue() != nil {
				return 0
			}
			continue
		}
		if found {
			return 0
		}
		found = true
		raw, err := d.ReadValue()
		if err != nil {
			return 0
		}
		id = newRequestID(raw, lastID)
	}
	if end, err := d.ReadToken(); err != nil || end.Kind() != '}' {
		return 0
	}
	if _, err := d.ReadToken(); err != io.EOF {
		return 0
	}
	return id
}

// JSON decoding alone doesn't enforce required keys or reject explicit nulls.
func params[T interface{}](raw json.RawMessage, dst *T) *protocolError {
	var v T
	value := reflect.ValueOf(&v).Elem()
	d := jsontext.NewDecoder(bytes.NewReader(raw))
	if dst != nil && value.Kind() == reflect.Struct && readParam(d, value) {
		if _, err := d.ReadToken(); err == io.EOF {
			*dst = v
			return nil
		}
	}
	return &protocolError{Code: "invalid_params", Message: "Expected a parameter object with exact field names and types, all required fields, and no null values."}
}

func readParam(d *jsontext.Decoder, dst reflect.Value) bool {
	if raw, ok := dst.Addr().Interface().(*opaqueJSON); ok {
		v, err := d.ReadValue()
		*raw = append(opaqueJSON(nil), v...)
		return err == nil
	}
	if d.PeekKind() == 'n' {
		return false
	}
	if dst.Kind() == reflect.Pointer {
		dst.Set(reflect.New(dst.Type().Elem()))
		return readParam(d, dst.Elem())
	}
	if raw, ok := dst.Addr().Interface().(*json.RawMessage); ok {
		return jsonv2.UnmarshalDecode(d, raw) == nil
	}
	switch dst.Kind() {
	case reflect.Struct:
		return readParamObject(d, dst)
	case reflect.Slice:
		if token, err := d.ReadToken(); err != nil || token.Kind() != '[' {
			return false
		}
		dst.Set(reflect.MakeSlice(dst.Type(), 0, 0))
		for d.PeekKind() != ']' {
			item := reflect.New(dst.Type().Elem()).Elem()
			if !readParam(d, item) {
				return false
			}
			dst.Set(reflect.Append(dst, item))
		}
		_, err := d.ReadToken()
		return err == nil
	case reflect.String, reflect.Bool, reflect.Int, reflect.Int64, reflect.Float64:
		return jsonv2.UnmarshalDecode(d, dst.Addr().Interface()) == nil
	case reflect.Invalid, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr, reflect.Float32, reflect.Complex64, reflect.Complex128, reflect.Array, reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.UnsafePointer:
		return false
	}
	return false
}

func readParamObject(d *jsontext.Decoder, dst reflect.Value) bool {
	if token, err := d.ReadToken(); err != nil || token.Kind() != '{' {
		return false
	}
	type field struct {
		index    int
		optional bool
	}
	fields := make(map[string]field, dst.NumField())
	required := 0
	for i := 0; i < dst.NumField(); i++ {
		f := dst.Type().Field(i)
		name, options, _ := strings.Cut(f.Tag.Get("json"), ",")
		if !f.IsExported() || name == "-" {
			continue
		}
		if name == "" {
			name = f.Name
		}
		optional := slices.Contains(strings.Split(options, ","), "omitempty")
		fields[name] = field{i, optional}
		if !optional {
			required++
		}
	}
	for d.PeekKind() == '"' {
		key, err := d.ReadToken()
		if err != nil {
			return false
		}
		f, ok := fields[key.String()]
		if !ok || !readParam(d, dst.Field(f.index)) {
			return false
		}
		if !f.optional {
			required--
		}
	}
	token, err := d.ReadToken()
	return err == nil && token.Kind() == '}' && required == 0
}

type usage struct {
	Input      int     `json:"input"`
	Output     int     `json:"output"`
	CacheRead  int     `json:"cache_read"`
	CacheWrite int     `json:"cache_write"`
	Reasoning  int     `json:"reasoning"`
	Cost       float64 `json:"cost"`
}

func wireUsage(u core.Usage) usage {
	return usage{Input: u.Input, Output: u.Output, CacheRead: u.CacheRead, CacheWrite: u.CacheWrite, Reasoning: u.Reasoning, Cost: u.Cost}
}

type block struct {
	Type   string          `json:"type"`
	Text   *string         `json:"text,omitempty"`
	CallID *string         `json:"call_id,omitempty"`
	Name   *string         `json:"name,omitempty"`
	Args   json.RawMessage `json:"args,omitempty"`
	MIME   *string         `json:"mime,omitempty"`
	Blob   *string         `json:"blob,omitempty"`
}

func wireBlock(b core.Block) block {
	out := block{Type: string(b.Type)}
	switch b.Type {
	case core.BlockText, core.BlockThinking:
		out.Text = &b.Text
	case core.BlockToolCall:
		out.CallID, out.Name, out.Args = &b.CallID, &b.Name, bytes.Clone(b.Args)
		if len(out.Args) == 0 {
			out.Args = json.RawMessage("null")
		}
	case core.BlockImage:
		out.MIME, out.Blob = &b.MIME, &b.Blob
	}
	return out
}

func wireBlocks(in []core.Block) []block {
	out := make([]block, len(in))
	for i, b := range in {
		out[i] = wireBlock(b)
	}
	return out
}

type message struct {
	Role       string  `json:"role"`
	Blocks     []block `json:"blocks"`
	CallID     string  `json:"call_id,omitempty"`
	ToolName   string  `json:"tool_name,omitempty"`
	IsError    *bool   `json:"is_error,omitempty"`
	Provider   string  `json:"provider,omitempty"`
	API        string  `json:"api,omitempty"`
	Model      string  `json:"model,omitempty"`
	Thinking   string  `json:"thinking,omitempty"`
	Usage      *usage  `json:"usage,omitempty"`
	StopReason string  `json:"stop_reason,omitempty"`
}

func wireMessage(m *core.Message) *message {
	if m == nil {
		return nil
	}
	out := &message{
		Role: string(m.Role), Blocks: wireBlocks(m.Blocks), CallID: m.CallID, ToolName: m.ToolName,
		Provider: m.Provider, API: m.API, Model: m.Model, Thinking: m.Thinking, StopReason: string(m.StopReason),
	}
	if m.Role == core.RoleTool || m.IsError {
		isError := m.IsError
		out.IsError = &isError
	}
	if m.Usage != nil {
		u := wireUsage(*m.Usage)
		out.Usage = &u
	}
	return out
}

type eventNotification struct {
	Type        string      `json:"type"`
	Source      string      `json:"source"`
	SubagentID  string      `json:"subagent_id,omitempty"`
	OperationID *string     `json:"operation_id"`
	Kind        string      `json:"kind"`
	Data        interface{} `json:"data"`
}

type displayImage struct {
	Name   string `json:"name"`
	MIME   string `json:"mime"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

type toolStartData struct {
	Call         *block `json:"call"`
	ParentCallID string `json:"parent_call_id"`
}

type checkStartData struct {
	Command string `json:"command"`
	File    string `json:"file"`
}

// evCommitted is the wire kind of the initial prompt's EvDelivered: its
// durable acknowledgement.
const evCommitted core.EventKind = "committed"

func eventFrame(e core.Event, operationID, subagentID string, requestID int64, followUp bool) eventNotification {
	f := eventNotification{Type: "event", Source: "root", Kind: string(e.Kind), Data: struct{}{}}
	if subagentID != "" {
		f.Source, f.SubagentID = "subagent", subagentID
	} else if operationID != "" {
		f.OperationID = &operationID
	}
	switch e.Kind {
	case core.EvDelta:
		f.Data = struct {
			Kind string `json:"kind"`
			Text string `json:"text"`
		}{string(e.Delta.Kind), e.Delta.Text}
	case core.EvAssistant:
		f.Data = struct {
			Message *message `json:"message"`
		}{wireMessage(e.Message)}
	case core.EvToolStart, core.EvToolEnd:
		start := toolStartData{ParentCallID: e.Parent}
		if e.Call != nil {
			call := wireBlock(*e.Call)
			start.Call = &call
		}
		f.Data = start
		if e.Kind == core.EvToolEnd {
			f.Data = struct {
				toolStartData
				Message   *message `json:"message"`
				ElapsedMS int64    `json:"elapsed_ms"`
				Read      bool     `json:"read"`
			}{start, wireMessage(e.Message), e.Elapsed.Milliseconds(), e.Read}
		}
	case core.EvNotice:
		f.Data = struct {
			Text string `json:"text"`
		}{e.Text}
	case core.EvRetry:
		f.Data = struct {
			Text    string `json:"text"`
			DelayMS int64  `json:"delay_ms"`
		}{e.Text, e.Delay.Milliseconds()}
	case core.EvRunEnd:
		f.Data = struct {
			Error *protocolError `json:"error"`
		}{eventError(e.Err)}
	case core.EvCheckStart, core.EvCheckEnd:
		var c core.CheckResult
		if e.Check != nil {
			c = *e.Check
		}
		start := checkStartData{c.Command, c.File}
		f.Data = start
		if e.Kind == core.EvCheckEnd {
			f.Data = struct {
				checkStartData
				ExitCode  int      `json:"exit_code"`
				Passed    bool     `json:"passed"`
				TimedOut  bool     `json:"timed_out"`
				Cancelled bool     `json:"cancelled"`
				ElapsedMS int64    `json:"elapsed_ms"`
				OpenSteps []string `json:"open_steps"`
			}{start, c.ExitCode, c.Passed, c.TimedOut, c.Cancelled, c.Elapsed.Milliseconds(), append([]string{}, c.OpenSteps...)}
		}
	case core.EvRunRecord:
		f.Data = struct {
			Record *core.RunRecord `json:"record"`
		}{e.Record}
	case core.EvDelivered:
		var q core.QueuedMessage
		if e.Queued != nil {
			q = *e.Queued
		}
		images := make([]displayImage, len(q.DisplayImages))
		for i, im := range q.DisplayImages {
			images[i] = displayImage{im.Name, im.MIME, im.Width, im.Height}
		}
		f.Data = struct {
			RequestID     *int64         `json:"request_id"`
			Text          string         `json:"text"`
			DisplayText   string         `json:"display_text"`
			Images        []block        `json:"images"`
			DisplayImages []displayImage `json:"display_images"`
			FollowUp      bool           `json:"follow_up"`
			EntryID       *string        `json:"entry_id"`
			Offset        int64          `json:"offset,omitempty"`
			clientFields
		}{optionalID(requestID), q.Text, q.Display, wireBlocks(q.Images), images, followUp, optionalString(e.EntryID), e.Offset, wireClient(q)}
	case evCommitted:
		var metadata json.RawMessage
		var text, displayText string
		if e.Queued != nil {
			metadata = e.Queued.Metadata
			if requestID == 0 {
				text = e.Queued.Text
				displayText = e.Queued.Display
			}
		}
		f.Data = struct {
			RequestID   *int64          `json:"request_id"`
			EntryID     string          `json:"entry_id"`
			Offset      int64           `json:"offset,omitempty"`
			Metadata    json.RawMessage `json:"metadata,omitempty"`
			Text        string          `json:"text,omitempty"`
			DisplayText string          `json:"display_text,omitempty"`
		}{optionalID(requestID), e.EntryID, e.Offset, metadata, text, displayText}
	case core.EvRunStart:
		// Events without a payload send an empty data object.
	}
	return f
}

// clientFields are a delivered input's metadata and, for a client entry, its
// kind and data, all as the client sent them.
type clientFields struct {
	Metadata   json.RawMessage `json:"metadata,omitempty"`
	ClientKind string          `json:"client_kind,omitempty"`
	Data       json.RawMessage `json:"data,omitempty"`
}

func wireClient(q core.QueuedMessage) clientFields {
	c := clientFields{Metadata: q.Metadata}
	if q.Client != nil {
		c.ClientKind, c.Data = q.Client.Kind, q.Client.Data
	}
	return c
}

func eventError(err error) *protocolError {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, context.Canceled):
		return &protocolError{Code: "cancelled", Message: "Operation aborted."}
	default:
		return &protocolError{Code: "operation_failed", Message: err.Error()}
	}
}
