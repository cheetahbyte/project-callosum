package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	goruntime "runtime"
	"slices"
	"strings"
)

// frozen is the whole set. Bundles name implementation texts by hash, since
// most versions share them.
type frozen struct {
	Go       string            `json:"go"`
	Platform string            `json:"platform"`
	Texts    map[string]string `json:"texts"`
	Bundles  []bundle          `json:"bundles"`
}

func hash(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:8])
}

func (b bundle) id() string { return hash(b.Case + "/" + b.Kind)[:6] }

// freeze joins the partial runs into one file and prints its hash.
func freeze(parts []string, out string) error {
	f := frozen{Go: goruntime.Version(), Platform: goruntime.GOOS + "/" + goruntime.GOARCH, Texts: map[string]string{}}
	for _, p := range parts {
		raw, err := os.ReadFile(p) //nolint:gosec // G304: a file the user names
		if err != nil {
			return err
		}
		var bs []bundle
		if err := json.Unmarshal(raw, &bs); err != nil {
			return err
		}
		f.Bundles = append(f.Bundles, bs...)
	}
	for _, b := range f.Bundles {
		for path, text := range b.Code {
			f.Texts[hash(text)] = text
			b.Code[path] = hash(text)
		}
	}
	slices.SortFunc(f.Bundles, func(a, b bundle) int {
		return strings.Compare(fmt.Sprint(a.Case, slices.Index(kinds, a.Kind)), fmt.Sprint(b.Case, slices.Index(kinds, b.Kind)))
	})
	raw, err := json.MarshalIndent(f, "", " ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	fmt.Println(len(f.Bundles), "versions, sha256", hash(string(raw)))
	return os.WriteFile(out, raw, 0o600)
}

func thaw(path string) (frozen, error) {
	var f frozen
	raw, err := os.ReadFile(path) //nolint:gosec // G304: a file the user names
	if err != nil {
		return f, err
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		return f, err
	}
	for _, b := range f.Bundles {
		for p, h := range b.Code {
			b.Code[p] = f.Texts[h]
		}
	}
	return f, nil
}
