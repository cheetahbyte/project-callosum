package session

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"

	"github.com/cheetahbyte/axon/internal/core"
)

// ErrNoResult says that a log holds no result for a tool call.
var ErrNoResult = errors.New("no result for this call in the session file")

// ToolResult reads the tool call callID and its result from the log at
// path, for a view that shows them on demand. Only lines that contain callID
// are decoded; the last ones found win. call is zero when the log holds the
// result but not the call.
func ToolResult(path, callID string) (call core.Block, result *core.Message, err error) { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	if callID == "" {
		return call, nil, ErrNoResult
	}
	f, err := os.Open(path) // #nosec G304 -- path is user- or session-supplied; reading it is the tool's purpose
	if err != nil {
		return call, nil, err
	}
	defer func() { _ = f.Close() }()
	r := bufio.NewReaderSize(f, 64<<10)
	id := []byte(callID)
	var found *core.Message
	var buf []byte
	for {
		buf, err = readLine(r, buf[:0])
		if err == nil && bytes.Contains(buf, id) {
			var e Entry
			if json.Unmarshal(buf, &e) == nil && e.Kind == KindMessage && e.Message != nil {
				switch m := e.Message; m.Role {
				case core.RoleTool:
					if m.CallID == callID {
						found = m
					}
				case core.RoleAssistant:
					for _, b := range m.Blocks {
						if b.Type == core.BlockToolCall && b.CallID == callID {
							call = b
						}
					}
				case core.RoleUser:
					// User messages carry no tool result.
				}
			}
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return call, nil, err
		}
	}
	if found == nil {
		return call, nil, ErrNoResult
	}
	return call, found, nil
}
