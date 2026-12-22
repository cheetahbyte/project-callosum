package runtime_test

import (
	json "encoding/json/v2"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func bearAvatar(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile("../../testdata/avatar/bear.json")
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// edited replaces exactly one occurrence, so a changed fixture can't turn a case into a no-op.
func edited(t *testing.T, source, old, replacement string) string {
	t.Helper()
	if strings.Count(source, old) != 1 {
		t.Fatalf("%q occurs %d times in the fixture", old, strings.Count(source, old))
	}
	return strings.Replace(source, old, replacement, 1)
}

func jsonObject(t *testing.T, source string) map[string]any {
	t.Helper()
	var object map[string]any
	if err := json.Unmarshal([]byte(source), &object); err != nil {
		t.Fatal(err)
	}
	return object
}

func TestAvatarV2SurvivesReopenUnchanged(t *testing.T) {
	bear := bearAvatar(t)
	for name, tc := range map[string]struct{ definition, material, color string }{
		"defaults":            {bear, "soft", "#a8693f"},
		"render overrides":    {edited(t, bear, `"version": 2,`, `"version": 2, "material": "metal", "color": "#123456",`), "metal", "#123456"},
		"short palette color": {edited(t, bear, `#a8693f`, `#A6f`), "soft", "#aa66ff"},
		"no body color":       {edited(t, bear, `"body": "#a8693f", `, ``), "soft", "#8e8e93"},
		"explicit zero raise": {edited(t, bear, `"raise": 2`, `"raise": 0`), "soft", "#a8693f"},
		"no optional fields":  {`{"version":2,"id":"box","name":"Box","body":{"path":"M20 20H80V80H20Z"},"eyes":{"x":50,"y":50,"spacing":18,"scale":1}}`, "soft", "#8e8e93"},
	} {
		t.Run(name, func(t *testing.T) {
			rt, checkout, data := host(t, runtime.Seams{})
			ada, namesake := createAssistant(t, rt, "ada"), createAssistant(t, rt, "bear")
			if err := runtime.ValidateAvatarJSON(tc.definition); err != nil {
				t.Fatalf("preflight: %v", err)
			}
			if err := rt.SetAssistantAvatarJSON(t.Context(), ada.ID, tc.definition); err != nil {
				t.Fatalf("save: %v", err)
			}
			reopened := runtime.New(runtime.Options{DataDir: data, Workspace: checkout})
			list, err := reopened.ReadAssistants(t.Context())
			if err != nil || len(list.Assistants) != 2 {
				t.Fatalf("reopen: %+v, %v", list, err)
			}
			for _, a := range list.Assistants {
				if a.ID == namesake.ID && a.Avatar.Chosen {
					t.Error("the art ID selected an assistant")
				}
				if a.ID != ada.ID {
					continue
				}
				encoded, err := json.Marshal(a.Avatar)
				if err != nil {
					t.Fatal(err)
				}
				want := jsonObject(t, tc.definition)
				want["shape"], want["chosen"], want["material"], want["color"] = "custom", true, tc.material, tc.color
				if got := jsonObject(t, string(encoded)); !reflect.DeepEqual(got, want) {
					t.Errorf("reopened avatar:\n got %v\nwant %v", got, want)
				}
			}
		})
	}
}

const (
	boxPath    = `M20 20H80V80H20Z`
	boxAvatar  = `{"version":2,"id":"box","name":"Box","body":{"path":"` + boxPath + `"},"eyes":{"x":50,"y":40,"spacing":18,"scale":1}}`
	boxFeature = `M40 60H60V70H40Z`
)

func TestAvatarV2AcceptsRendererPaths(t *testing.T) {
	for name, path := range map[string]string{
		"relative":                 `m20 20h60v60h-60z`,
		"implicit lines":           `M20,20 80,20 80,80 20,80Z`,
		"implicitly closed":        `M20 20H80V80H20`,
		"smooth cubic":             `M20 50C20 10 80 10 80 50S20 90 20 50Z`,
		"smooth quadratic":         `M20 50Q20 20 50 20T80 50T50 80T20 50Z`,
		"arcs":                     `M20 50A30 30 0 0 1 80 50A30 30 0 0 1 20 50Z`,
		"off-center large arc":     `M50 20A30 30 0 1 1 20 50V20Z`,
		"arc radii grow to fit":    `M20 50A1 1 0 0 1 80 50A1 1 0 0 1 20 50Z`,
		"hole beside the eyes":     boxPath + `M45 60V70H55V60Z`,
		"relative second subpath":  boxPath + `m-10 0h20v20h-20z`,
		"control outside the area": `M20 20Q50 -5 80 20V80H20Z`,
	} {
		t.Run(name, func(t *testing.T) {
			if err := runtime.ValidateAvatarJSON(edited(t, boxAvatar, boxPath, path)); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestAvatarV2RejectsWhatTheRendererRejects(t *testing.T) {
	bear := bearAvatar(t)
	const nose = `M50 57.5C54 57.5 57 59 57 61.5C57 64.5 53 67 50 67C47 67 43 64.5 43 61.5C43 59 46 57.5 50 57.5Z`
	bodyPath := func(path string) string { return edited(t, boxAvatar, boxPath, path) }
	featurePath := func(path string) string { return edited(t, bear, nose, path) }
	for name, tc := range map[string]struct{ definition, field string }{
		"version 1 with v2 fields":  {edited(t, bear, `"version": 2`, `"version": 1`), "version"},
		"unknown version":           {edited(t, bear, `"version": 2`, `"version": 3`), "version"},
		"v2 fields without version": {edited(t, bear, `"version": 2,`, ``), "definition"},
		"missing art ID":            {edited(t, bear, `"id": "bear",`, ``), "id"},
		"art ID is not a slug":      {edited(t, bear, `"id": "bear"`, `"id": "Bear-"`), "id"},
		"missing name":              {edited(t, bear, `"name": "Bear",`, ``), "name"},
		"unknown field":             {edited(t, bear, `"version": 2,`, `"version": 2, "script": "",`), "definition"},
		"unknown feature field":     {edited(t, bear, `"raise": 2`, `"depth": 2`), "definition"},
		"mixed with a preset":       {edited(t, bear, `"version": 2,`, `"version": 2, "shape": "mug",`), "definition"},
		"duplicate palette name":    {edited(t, bear, `"dark": "#33211a"`, `"dark": "#33211a", "dark": "#000000"`), "definition"},
		"null optional field":       {edited(t, bear, `"raise": 2`, `"raise": null`), "definition"},
		"unknown material":          {edited(t, bear, `"version": 2,`, `"version": 2, "material": "",`), "material"},
		"malformed color override":  {edited(t, bear, `"version": 2,`, `"version": 2, "color": "red",`), "color"},
		"over 8192 bytes":           {bear + strings.Repeat(" ", 8193-len(bear)), "definition"},

		"empty path":                {bodyPath(``), "body.path"},
		"path without a move":       {bodyPath(`L20 20H80V80H20Z`), "body.path"},
		"unsupported command":       {bodyPath(`M20 20H80V80H20ZX`), "body.path"},
		"missing coordinate":        {bodyPath(`M20 20H80V80L20Z`), "body.path"},
		"numbers after close":       {bodyPath(boxPath + `20 20`), "body.path"},
		"second close":              {bodyPath(boxPath + `Z`), "body.path"},
		"arc flag out of range":     {bodyPath(`M20 50A30 30 0 2 1 80 50A30 30 0 0 1 20 50Z`), "body.path"},
		"negative arc radius":       {bodyPath(`M20 50A-30 30 0 0 1 80 50A30 30 0 0 1 20 50Z`), "body.path"},
		"control far outside":       {bodyPath(`M20 20Q50 -21 80 20V80H20Z`), "body.path"},
		"curve leaves safe area":    {bodyPath(`M20 20Q50 -10 80 20V80H20Z`), "body.path"},
		"second part leaves area":   {bodyPath(boxPath + `M80 40H95V60H80Z`), "body.path"},
		"over 16 subpaths":          {bodyPath(strings.Repeat(boxPath, 17)), "body.path"},
		"over 400 segments":         {bodyPath(`M20 20` + strings.Repeat(`H80`, 400) + `V80H20Z`), "body.path"},
		"path over 6000 bytes":      {bodyPath(boxPath + strings.Repeat(" ", 6000)), "body.path"},
		"body too small":            {bodyPath(`M35 30H65V50H35Z`), "body.path"},
		"hole leaves too thin body": {bodyPath(boxPath + `M22 22V78H78V22Z`), "body.path"},
		"eyes in a hole":            {bodyPath(boxPath + `M35 30V50H65V30Z`), "eyes"},

		"palette color":         {edited(t, bear, `#f0d3a6`, `cream`), "palette.cream"},
		"palette name":          {edited(t, bear, `"dark": "#33211a"`, `"dark": "#33211a", "Off White": "#ffffff"`), "palette"},
		"over 8 palette colors": {edited(t, bear, `"dark": "#33211a"`, `"dark": "#33211a","a":"#000","b":"#000","c":"#000","d":"#000","e":"#000","f":"#000"`), "palette"},

		"over 12 features":         {edited(t, bear, `"features": [`, `"features": [`+strings.Repeat(`{"id":"x","path":"`+boxFeature+`","fill":"body"},`, 10)), "features"},
		"feature ID":               {edited(t, bear, `"id": "nose"`, `"id": "the nose"`), "features[2].id"},
		"repeated feature ID":      {edited(t, bear, `"id": "nose"`, `"id": "muzzle"`), "features[2].id"},
		"fill not in palette":      {edited(t, bear, `"fill": "dark"`, `"fill": "black"`), "features[2].fill"},
		"negative raise":           {edited(t, bear, `"raise": 2`, `"raise": -1`), "features[2].raise"},
		"raise over 8":             {edited(t, bear, `"raise": 2`, `"raise": 8.1`), "features[2].raise"},
		"malformed feature path":   {featurePath(`hello`), "features[2].path"},
		"feature off the body":     {featurePath(`M2 2H20V20H2Z`), "features[2].path"},
		"feature outline too thin": {featurePath(boxFeature + `M40 72H60V73H40Z`), "features[2].path"},

		"mouth too narrow":        {edited(t, bear, `"width": 12`, `"width": 4.9`), "mouth.width"},
		"mouth too wide":          {edited(t, bear, `"width": 12`, `"width": 41`), "mouth.width"},
		"mouth without width":     {edited(t, bear, `, "width": 12`, ``), "mouth.width"},
		"open mouth off the body": {edited(t, bear, `"y": 71`, `"y": 84`), "mouth"},
	} {
		t.Run(name, func(t *testing.T) {
			var input *inference.InputError
			if err := runtime.ValidateAvatarJSON(tc.definition); !errors.As(err, &input) || input.Field != tc.field {
				t.Fatalf("got %v, want an error in %s", err, tc.field)
			}
		})
	}
}

func TestAvatarV2AcceptsFeaturesAlongTheBodyEdge(t *testing.T) {
	withFeature := func(path string) string {
		return edited(t, boxAvatar, `"scale":1}`, `"scale":1},"features":[{"id":"edge","path":"`+path+`","fill":"body","raise":8}]`)
	}
	for _, path := range []string{boxPath, `M19 60H40V70H19Z`} {
		if err := runtime.ValidateAvatarJSON(withFeature(path)); err != nil {
			t.Errorf("%s: %v", path, err)
		}
	}
	if err := runtime.ValidateAvatarJSON(withFeature(`M18.9 60H40V70H18.9Z`)); err == nil {
		t.Error("a feature more than one unit off the body was accepted")
	}
}
