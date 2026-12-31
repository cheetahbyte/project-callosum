package inference

import (
	"context"
	"encoding/json"
	"errors"
)

const maxCodeValueKeys = 128

type codeValueRecorder interface {
	StoreCodeValue(context.Context, string, string, int) (bool, error)
	LoadCodeValue(context.Context, string) (string, error)
}

func (r *run) codeValue(ctx context.Context, s runInput, name string, raw json.RawMessage) (string, bool, error) {
	if err := ctx.Err(); err != nil {
		return "", false, err
	}
	args, valid := parseCodeValueArgs(raw)
	if !valid {
		return "invalid code value arguments (key must contain 1 to 256 bytes)", true, nil
	}
	persisted, _ := s.rec.(codeValueRecorder)
	switch name {
	case "__store":
		if !json.Valid(args.Value) {
			return "store requires a JSON value", true, nil
		}
		return r.storeCodeValue(ctx, persisted, args.Key, string(args.Value))
	case "__load_value":
		if persisted != nil {
			value, err := persisted.LoadCodeValue(ctx, args.Key)
			if err != nil {
				return r.codeValueFailure(err)
			}
			return value, false, nil
		}
		if value, ok := r.codeValues[args.Key]; ok {
			return value, false, nil
		}
		return "null", false, nil
	default:
		return "unknown code value operation", true, nil
	}
}

type codeValueArgs struct {
	Key   string          `json:"key"`
	Value json.RawMessage `json:"value"`
}

func parseCodeValueArgs(raw json.RawMessage) (codeValueArgs, bool) {
	var args codeValueArgs
	if len(raw) > 64<<10 || json.Unmarshal(raw, &args) != nil {
		return codeValueArgs{}, false
	}
	return args, len(args.Key) > 0 && len(args.Key) <= 256
}

func (r *run) storeCodeValue(ctx context.Context, persisted codeValueRecorder, key, value string) (string, bool, error) {
	const full = "conversation code value limit reached"
	if persisted != nil {
		stored, err := persisted.StoreCodeValue(ctx, key, value, maxCodeValueKeys)
		if err != nil {
			return r.codeValueFailure(err)
		}
		if !stored {
			return full, true, nil
		}
		return "null", false, nil
	}
	if r.codeValues == nil {
		r.codeValues = make(map[string]string)
	}
	if _, ok := r.codeValues[key]; !ok && len(r.codeValues) >= maxCodeValueKeys {
		return full, true, nil
	}
	r.codeValues[key] = value
	return "null", false, nil
}

func (r *run) codeValueFailure(err error) (string, bool, error) {
	if !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
		r.setStoreFailure("could not access saved code values")
	}
	return "", false, err
}
