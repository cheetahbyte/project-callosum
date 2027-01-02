package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	callosum "github.com/cheetahbyte/project-callosum"
	"github.com/cheetahbyte/project-callosum/internal/update"
)

func TestVersionCommandShowsInstalledAndUpdate(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{
			"tag_name": "v9.9.9",
			"html_url": "https://github.com/cheetahbyte/project-callosum/releases/tag/v9.9.9",
		})
	}))
	defer srv.Close()

	t.Setenv("CALLOSUM_HOME", t.TempDir())
	t.Setenv("CALLOSUM_UPDATE_URL", srv.URL)
	t.Setenv("CALLOSUM_NO_UPDATE_CHECK", "")

	var out, errOut bytes.Buffer
	if code := run([]string{"version", "--check"}, &out, &errOut); code != 0 {
		t.Fatalf("code = %d, stderr = %q", code, errOut.String())
	}
	got := out.String()
	if !strings.Contains(got, "callosum "+callosum.Version()) {
		t.Fatalf("missing installed version in %q", got)
	}
	if !strings.Contains(got, "Update available: v9.9.9") {
		t.Fatalf("missing update notice in %q", got)
	}

	out.Reset()
	errOut.Reset()
	if code := run([]string{"version", "--json"}, &out, &errOut); code != 0 {
		t.Fatalf("json code = %d, stderr = %q", code, errOut.String())
	}
	var st update.Status
	if err := json.Unmarshal(out.Bytes(), &st); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if st.Version != callosum.Version() || !st.UpdateAvailable || st.LatestVersion != "9.9.9" {
		t.Fatalf("unexpected json status: %+v", st)
	}
}
