package runtime

import "context"

func (r *recorder) StoreCodeValue(ctx context.Context, key, value string, maxKeys int) (bool, error) {
	return r.pending.StoreCodeValue(ctx, key, value, maxKeys)
}

func (r *recorder) LoadCodeValue(ctx context.Context, key string) (string, error) {
	return r.pending.LoadCodeValue(ctx, key)
}
