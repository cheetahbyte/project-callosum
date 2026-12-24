package runtime_test

import (
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

const rectangularAvatar = `{"body":{"path":"M6 20 Q6 27 6 40 L6 80 L94 80 L94 20Z"},"eyes":{"x":50,"y":45,"spacing":18,"scale":1.1},"material":"fluffy","color":"#8b5cf6"}`

const nimbus = `{"name":"Nimbus","body":{"path":"M20 60 Q5 30 35 25 Q50 8 70 25 Q94 25 90 60 Q85 90 50 85 Q15 90 20 60 Z"},"eyes":{"x":50,"y":45,"spacing":18,"scale":1.1},"material":"fluffy","color":"#8b5cf6"}`

func TestValidateAvatarJSON(t *testing.T) {
	for _, valid := range []string{
		`{"shape":"sprout","material":"glass","color":"#10b981"}`,
		nimbus,
		rectangularAvatar,
		`{"body":{"path":"M 20,20 80,20 L80 60 C80 85 60 90 50 90 C40 90 20 85 20 60Z"},"eyes":{"x":50,"y":45,"spacing":18,"scale":1.1},"material":"fluffy","color":"#8b5cf6"}`,
	} {
		if err := runtime.ValidateAvatarJSON(valid); err != nil {
			t.Errorf("valid proposal rejected: %s: %v", valid, err)
		}
	}
	for name, proposal := range map[string]string{
		"not an object":                      `null`,
		"trailing value":                     nimbus + ` {}`,
		"assistant identity":                 strings.Replace(nimbus, `"name":"Nimbus"`, `"id":"ada"`, 1),
		"duplicate material":                 strings.Replace(nimbus, `"material":`, `"material":"fluffy","material":`, 1),
		"mixed preset and custom":            `{"shape":"chat",` + nimbus[1:],
		"invalid color":                      strings.Replace(nimbus, `#8b5cf6`, `red`, 1),
		"unknown material":                   strings.Replace(nimbus, `fluffy`, `sparkling`, 1),
		"null name":                          strings.Replace(nimbus, `"Nimbus"`, `null`, 1),
		"unexpected nested key":              strings.Replace(nimbus, `"path":`, `"script":"wake()","path":`, 1),
		"relative command":                   strings.Replace(nimbus, `M20`, `m20`, 1),
		"malformed number":                   strings.Replace(nimbus, `Q5`, `Q5e`, 1),
		"malformed comma":                    strings.Replace(nimbus, `Q5`, `Q,5`, 1),
		"open silhouette":                    strings.Replace(nimbus, `60 Z`, `60`, 1),
		"second silhouette":                  strings.Replace(nimbus, `60 Z`, `60 Z M20 20L30 20L30 30Z`, 1),
		"out of safe area":                   strings.Replace(nimbus, `M20 60`, `M5.99 60`, 1),
		"excess commands":                    strings.Replace(nimbus, `60 Z`, `60 `+strings.Repeat(`L20 60 `, 128)+`Z`, 1),
		"excess path bytes":                  strings.Replace(nimbus, `M20`, strings.Repeat(" ", 4096)+`M20`, 1),
		"repeated outline does not add fill": `{"body":{"path":"M30 38 L70 38 L70 52 L30 52 L30 38 L70 38 L70 52 L30 52 Z"},"eyes":{"x":50,"y":45,"spacing":18,"scale":0.6},"material":"fluffy","color":"#8b5cf6"}`,
		"degenerate body":                    strings.Replace(nimbus, `Q5 30 35 25 Q50 8 70 25 Q94 25 90 60 Q85 90 50 85 Q15 90 20 60`, `L30 60 L40 60`, 1),
		"eye center outside":                 strings.Replace(nimbus, `"x":50`, `"x":14`, 1),
		"eye edge outside":                   strings.Replace(rectangularAvatar, `"y":45`, `"y":77`, 1),
		"eye spacing too small":              strings.Replace(nimbus, `"spacing":18`, `"spacing":6`, 1),
		"eye spacing too large":              strings.Replace(nimbus, `"spacing":18`, `"spacing":41`, 1),
		"eye scale out of range":             strings.Replace(nimbus, `"scale":1.1`, `"scale":1.81`, 1),
		"eye number null":                    strings.Replace(nimbus, `"y":45`, `"y":null`, 1),
		"eye number missing":                 strings.Replace(nimbus, `"y":45,`, ``, 1),
	} {
		t.Run(name, func(t *testing.T) {
			if err := runtime.ValidateAvatarJSON(proposal); err == nil {
				t.Fatalf("invalid proposal accepted: %.120s", proposal)
			}
		})
	}
}

func TestAssistantAvatarCustomLookPersistsAndGuidesRevisions(t *testing.T) {
	rt, checkout, data := host(t, runtime.Seams{})
	ctx := t.Context()
	ada := createAssistant(t, rt, "ada")
	other := createAssistant(t, rt, "other")
	saved := strings.Replace(nimbus, `"Nimbus"`, `"Saved Nimbus"`, 1)
	if err := rt.SetAssistantAvatarJSON(ctx, ada.ID, saved); err != nil {
		t.Fatal(err)
	}
	reopened := runtime.New(runtime.Options{DataDir: data, Workspace: checkout})
	list, err := reopened.ReadAssistants(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Assistants) != 2 || list.Assistants[0].ID != ada.ID || list.Assistants[1].ID != other.ID || list.Assistants[1].Avatar.Chosen {
		t.Fatalf("custom look affected another assistant: %+v", list)
	}
	look := list.Assistants[0].Avatar
	if look.Shape != "custom" || !look.Chosen || look.CustomAvatar == nil || look.Name != "Saved Nimbus" || look.Eyes.Spacing != 18 {
		t.Fatalf("reopened avatar: %+v", look)
	}
	gateway := newScripted(t, func(_ int, req wire.Request) string {
		for _, part := range []string{saved, "```avatar", "watering-can", "validate_avatar", "string argument `definition`", "Bot Mascot v2", "palette", "features", "mouth"} {
			if !strings.Contains(req.System, part) {
				t.Errorf("missing revision guidance %q", part)
			}
		}
		return answer("Still Nimbus.")
	})
	if _, err := reopened.AssistantChat(deadline(t), ada.ID, "Describe your current avatar", runtime.AgentRunOptions{Model: gateway.model()}); err != nil {
		t.Fatal(err)
	}
	if _, err := reopened.RemoveAssistant(ctx, "ada"); err != nil {
		t.Fatal(err)
	}
	if err := reopened.SetAssistantAvatarJSON(ctx, ada.ID, rectangularAvatar); !errors.Is(err, runtime.ErrAssistantArchived) {
		t.Fatalf("archived assistant: %v", err)
	}
}

func TestMainChatWritesAvatarFile(t *testing.T) {
	rt, checkout, data := host(t, runtime.Seams{})
	ada := createAssistant(t, rt, "ada")
	bob := createAssistant(t, rt, "bob")
	path := filepath.Join(filepath.Dir(soulPath(t, rt, ada.ID)), "avatar.json")
	const definition = `{"shape":"sprout","material":"fluffy","color":"#10b981"}`
	checkArgs, _ := json.Marshal(map[string]string{"definition": definition})
	writeArgs, _ := json.Marshal(map[string]string{"path": "avatar.json", "content": definition})
	gateway := newScripted(t, func(n int, req wire.Request) string {
		switch n {
		case 0:
			for _, want := range []string{"avatar.json", "ordinary file tools", "without editing the file"} {
				if !strings.Contains(req.System, want) {
					t.Errorf("missing avatar guidance: %q", want)
				}
			}
			return calls(callBlock("check", "validate_avatar", string(checkArgs)))
		case 1:
			return calls(callBlock("write", "write", string(writeArgs)))
		default:
			return answer("Your avatar is now a fluffy sprout.")
		}
	})
	if _, err := rt.AssistantChat(deadline(t), ada.ID, "Change your avatar to a fluffy green sprout", runtime.AgentRunOptions{Model: gateway.model()}); err != nil {
		t.Fatal(err)
	}
	actual, err := os.ReadFile(path) // #nosec G304 -- path is in the test assistant workspace.
	if err != nil || string(actual) != definition {
		t.Fatalf("file: %s (%v)", actual, err)
	}
	view, err := reopen(data, checkout).ReadAssistants(t.Context())
	if err != nil || len(view.Assistants) != 2 || view.Assistants[0].Avatar.Material != "fluffy" || view.Assistants[0].Avatar.Shape != "sprout" || !view.Assistants[0].Avatar.Chosen || view.Assistants[0].Avatar.Problem != "" || view.Assistants[1].ID != bob.ID || view.Assistants[1].Avatar.Chosen {
		t.Fatalf("saved look or isolation lost: %+v (%v)", view, err)
	}
}

func TestAvatarFileMigrationAndExternalEdits(t *testing.T) {
	rt, checkout, data := host(t, runtime.Seams{})
	ada := createAssistant(t, rt, "ada")
	path := filepath.Join(filepath.Dir(soulPath(t, rt, ada.ID)), "avatar.json")
	db, err := sql.Open("sqlite", filepath.Join(data, "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	_, err = db.ExecContext(t.Context(), `INSERT INTO assistant_avatars (assistant_id, shape, material, color) VALUES (?, 'mug', 'soft', '#123456')`, ada.ID)
	if err != nil {
		t.Fatal(err)
	}
	look := func() runtime.AvatarItem {
		t.Helper()
		view, readErr := reopen(data, checkout).ReadAssistant(t.Context(), "ada")
		if readErr != nil {
			t.Fatal(readErr)
		}
		return view.Assistant.Avatar
	}
	if got := look(); !got.Chosen || got.Shape != "mug" || got.Problem != "" {
		t.Fatalf("legacy: %+v", got)
	}
	migrated, err := os.ReadFile(path) // #nosec G304 -- path is in the test assistant workspace.
	if err != nil || !strings.Contains(string(migrated), "#123456") {
		t.Fatalf("migration: %s (%v)", migrated, err)
	}
	write := func(text string) {
		t.Helper()
		if writeErr := os.WriteFile(path, []byte(text), 0o600); writeErr != nil { // #nosec G703 -- path is in the test assistant workspace.
			t.Fatal(writeErr)
		}
	}
	bear, err := os.ReadFile("../../testdata/avatar/bear.json")
	if err != nil {
		t.Fatal(err)
	}
	write(string(bear))
	if got := look(); got.CustomAvatar == nil || got.Version != 2 || got.Mouth == nil || len(got.Features) == 0 || got.Problem != "" {
		t.Fatalf("external edit: %+v", got)
	}
	write(`{"do not leak this field":`)
	if got := look(); got.CustomAvatar == nil || got.Version != 2 || !strings.Contains(got.Problem, "avatar.json") || strings.Contains(got.Problem, "do not leak") {
		t.Fatalf("invalid edit: %+v", got)
	}
	const fixed = `{"shape":"sprout","material":"matte","color":"#10b981"}`
	write(fixed)
	if got := look(); got.Shape != "sprout" || !got.Chosen || got.Problem != "" {
		t.Fatalf("fixed file: %+v", got)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if got := look(); got.Chosen || got.Problem != "" {
		t.Fatalf("deleted file resurrected old avatar: %+v", got)
	}
}
