package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"unicode/utf8"
)

// The limits of codemode stored values, in Unicode code points of the
// compact JSON that a store entry persists.
const (
	MaxStoreValueChars = 256000
	MaxStoreTotalChars = 1000000
)

// NormalizeStoreValue returns value as a store entry persists it, compacted
// and with the escaping of an entry line, and its length in code points.
func NormalizeStoreValue(value json.RawMessage) (normalized json.RawMessage, chars int, err error) {
	normalized, err = json.Marshal(value)
	if err != nil {
		return nil, 0, err
	}
	return normalized, utf8.RuneCount(normalized), nil
}

func normalizeStoreValues(values map[string]json.RawMessage) (map[string]json.RawMessage, map[string]int, error) {
	normalized := make(map[string]json.RawMessage, len(values))
	chars := make(map[string]int, len(values))
	for k, v := range values {
		if k == "" {
			return nil, nil, errors.New("a stored value has an empty key")
		}
		n, c, err := NormalizeStoreValue(v)
		if err != nil {
			return nil, nil, fmt.Errorf("the value of %q is not JSON: %v", k, err)
		}
		if c > MaxStoreValueChars {
			return nil, nil, fmt.Errorf("the value of %q has %d characters, over the limit of %d", k, c, MaxStoreValueChars)
		}
		normalized[k], chars[k] = n, c
	}
	return normalized, chars, nil
}

func storeTotalAfter(stored map[string]json.RawMessage, total int, chars map[string]int) int {
	for k, c := range chars {
		total += c - utf8.RuneCount(stored[k])
	}
	return total
}

// Store commits values as one group under the log's lock, checking the total
// against the current store first, so that readers and other commits see all
// of the group or none of it. A rejected commit writes nothing.
func (l *Log) Store(ctx context.Context, values map[string]json.RawMessage) error {
	normalized, chars, err := normalizeStoreValues(values)
	if err != nil {
		return err
	}
	keys := make([]string, 0, len(normalized))
	for k := range normalized {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	entries := make([]Entry, len(keys))
	lines := make([][]byte, len(keys))
	for i, k := range keys {
		entries[i] = Entry{Kind: KindStore, Key: k, Value: normalized[k]}
		if lines[i], err = encodeEntry(&entries[i]); err != nil {
			return err
		}
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if storeTotalAfter(l.stored, l.storedSize, chars) > MaxStoreTotalChars {
		return fmt.Errorf("stored values would exceed %d characters in total; none were stored", MaxStoreTotalChars)
	}
	for i := range entries {
		if err := l.appendLocked(entries[i], lines[i], false); err != nil {
			return fmt.Errorf("saving the value of %q failed after %d prior appends of this commit completed; its entry may still be in the session file: %w", keys[i], i, err)
		}
	}
	return nil
}
