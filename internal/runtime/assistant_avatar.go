package runtime

import (
	"cmp"
	"context"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"hash/fnv"
	"io/fs"
	"iter"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/inference"
)

// AssistantAvatar is an assistant's look: a bot-mascot shape, material and hex color.
type AssistantAvatar = history.AssistantAvatar

var (
	// AvatarShapes are the built-in shapes of the pinned bot-mascot renderer.
	AvatarShapes = []string{"chat", "controller", "barbell", "lightbulb", "mug", "sprout", "watering-can"}
	// AvatarMaterials are its surface materials.
	AvatarMaterials = []string{"flat", "fluffy", "glass", "matte", "metal", "soft"}
	avatarColors    = []string{"#ff6a1a", "#3b82f6", "#10b981", "#a855f7", "#f59e0b", "#ec4899", "#14b8a6"}
	hexColor        = regexp.MustCompile(`^#[0-9a-f]{6}$`)
)

// SetAssistantAvatar saves an active assistant's look. It starts nothing.
func (rt *Runtime) SetAssistantAvatar(ctx context.Context, assistantID string, a AssistantAvatar) error {
	if err := validateAvatar(a); err != nil {
		return err
	}
	definition, err := avatarDefinition(a)
	if err != nil {
		return err
	}
	return rt.saveAvatarDefinition(ctx, assistantID, definition)
}

func validateAvatar(a AssistantAvatar) error {
	switch {
	case a.Shape == customAvatarShape && a.Custom == nil, a.Shape != customAvatarShape && (a.Custom != nil || !slices.Contains(AvatarShapes, a.Shape)):
		return &inference.InputError{Field: "shape", Message: "unknown avatar shape"}
	case !slices.Contains(AvatarMaterials, a.Material):
		return &inference.InputError{Field: "material", Message: "unknown avatar material"}
	case !hexColor.MatchString(a.Color):
		return &inference.InputError{Field: "color", Message: "a color is #rrggbb in lowercase hex"}
	}
	if a.Custom != nil {
		return validateCustomAvatar(*a.Custom)
	}
	return nil
}

func (rt *Runtime) saveAvatarDefinition(ctx context.Context, id, definition string) error {
	store, err := rt.openStore(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }()
	return store.SaveAvatarFile(ctx, id, definition)
}

func avatarDefinition(a AssistantAvatar) (string, error) {
	if a.Custom == nil {
		return fmt.Sprintf(`{"shape":%q,"material":%q,"color":%q}`, a.Shape, a.Material, a.Color), nil
	}
	data, err := json.Marshal(struct {
		*history.CustomAvatar
		Material string `json:"material"`
		Color    string `json:"color"`
	}{a.Custom, a.Material, a.Color})
	return string(data), err
}

// defaultAvatar is stable for an ID, so every client shows the same look before one is chosen.
func defaultAvatar(assistantID string) AssistantAvatar {
	h := fnv.New32a()
	_, _ = h.Write([]byte(assistantID))
	n := uint64(h.Sum32())
	return AssistantAvatar{
		Shape:    AvatarShapes[n%uint64(len(AvatarShapes))],
		Material: "soft",
		Color:    avatarColors[(n/7)%uint64(len(avatarColors))],
	}
}

func assistantAvatar(ctx context.Context, store *history.Store, id string) AvatarItem {
	fallback := defaultAvatar(id)
	base := AvatarItem{Shape: fallback.Shape, Material: fallback.Material, Color: fallback.Color}
	text, err := store.ReadAvatarFile(id)
	snapshot, snapshotErr := store.ReadAvatarSnapshot(id)
	if errors.Is(err, fs.ErrNotExist) && errors.Is(snapshotErr, fs.ErrNotExist) {
		var seeded bool
		base, seeded = seedLegacyAvatar(ctx, store, id, base)
		if !seeded {
			return base
		}
		text, err = store.ReadAvatarFile(id)
	}
	if errors.Is(err, fs.ErrNotExist) {
		return base // Removing the live file resets the look to the default.
	}
	if err == nil {
		var avatar AssistantAvatar
		avatar, err = decodeAvatarJSON(text)
		if err == nil {
			if text != snapshot {
				_ = store.CacheAvatarFile(ctx, id, text)
			}
			return chosenAvatarItem(avatar)
		}
	}
	if snapshotErr == nil {
		if avatar, parseErr := decodeAvatarJSON(snapshot); parseErr == nil {
			base = chosenAvatarItem(avatar)
		}
	} else if legacy, ok, _ := store.LegacyAvatar(ctx, id); ok && validateAvatar(legacy) == nil {
		base = chosenAvatarItem(legacy)
	}
	if field, ok := errors.AsType[*inference.InputError](err); ok {
		base.Problem = "avatar.json: " + field.Message
	} else {
		base.Problem = "avatar.json: expected a readable UTF-8 regular file of at most 32 KiB"
	}
	return base
}

func seedLegacyAvatar(ctx context.Context, store *history.Store, id string, base AvatarItem) (AvatarItem, bool) {
	// Migrate only if neither file has ever been written. Never overwrite an
	// external edit, including one published during migration.
	legacy, ok, readErr := store.LegacyAvatar(ctx, id)
	if readErr != nil {
		base.Problem = "avatar.json: could not read the previous avatar"
		return base, false
	}
	if !ok {
		return base, false
	}
	definition, encodeErr := avatarDefinition(legacy)
	if encodeErr != nil || validateAvatar(legacy) != nil {
		base.Problem = "avatar.json: the previous avatar is invalid"
		return base, false
	}
	if seedErr := store.SeedAvatarFile(id, definition); seedErr != nil && !errors.Is(seedErr, fs.ErrExist) {
		base = chosenAvatarItem(legacy)
		base.Problem = "avatar.json: could not migrate the previous avatar"
		return base, false
	}
	return base, true
}

func chosenAvatarItem(a AssistantAvatar) AvatarItem {
	return AvatarItem{Shape: a.Shape, Material: a.Material, Color: a.Color, Chosen: true, CustomAvatar: a.Custom}
}

// Include the current look so a revision can change just one property.
func (rt *Runtime) avatarGuidance(ctx context.Context, id string) (string, error) {
	store, err := rt.openStore(ctx)
	if err != nil {
		return "", err
	}
	defer func() { _ = store.Close() }()
	look := assistantAvatar(ctx, store, id)
	current, err := avatarDefinition(AssistantAvatar{Shape: look.Shape, Material: look.Material, Color: look.Color, Custom: look.CustomAvatar})
	if err != nil {
		return "", err
	}
	repair := ""
	if look.Problem != "" {
		repair = " The file has a problem: " + look.Problem + ". The definition shown is the fallback look."
	}
	const example = `{"name":"Nimbus","body":{"path":"M20 60 Q5 30 35 25 Q50 8 70 25 Q94 25 90 60 Q85 90 50 85 Q15 90 20 60 Z"},"eyes":{"x":50,"y":45,"spacing":18,"scale":1.1},"material":"fluffy","color":"#8b5cf6"}`
	return fmt.Sprintf("Your displayed avatar definition is %s.%s Your editable design is `avatar.json` in this main chat workspace, next to MEMORY.md. When asked to change or apply your avatar, use the ordinary file tools to read and then update `avatar.json` (or create it if missing); a valid saved file takes effect without a separate Apply. When asked only to show, preview, or brainstorm a design, reply with a fenced avatar block without editing the file. A fenced block alone never saves anything. Before writing or proposing, use the validate_avatar tool with string argument `definition` containing the proposed JSON. Validate supplied art unchanged first. If it is invalid, explain why before changing it. For a simple original silhouette:\n"+
		"```avatar\n%s\n```\n"+
		"Name is optional and descriptive, never an identity. Use one closed absolute M/L/Q/C/Z path, within 6–94 on both axes, at most 128 commands and 4096 path bytes. Center the pair at eyes.x and eyes.y; keep both eyes inside the body. Scale is 0.6–1.8; spacing is at least 7 times scale and at most 40.\n"+
		"For Bot Mascot v2, preserve version:2, id (art only), name, body and eyes, plus optional palette, ordered features and mouth. Compound paths may have multiple closed outlines. Keep feature fill and raise. Material and color are optional; defaults are soft and palette.body. Never simplify supplied art unless asked.\n"+
		"For a preset instead:\n```avatar\n{\"shape\":\"sprout\",\"material\":\"glass\",\"color\":\"#10b981\"}\n```\n"+
		"Preset shapes: %s. Materials: %s. Color: lowercase #rrggbb.",
		current, repair, example, strings.Join(AvatarShapes, ", "), strings.Join(AvatarMaterials, ", ")), nil
}

// ValidateAvatarJSON preflights a preset or custom proposal without opening a store.
// A native renderer still validates the definition before previewing it.
func ValidateAvatarJSON(definition string) error {
	_, err := parseAvatarJSON(definition)
	return err
}

// PreviewAvatarJSON validates a proposal and returns the same look that would be saved.
func PreviewAvatarJSON(definition string) (AvatarItem, error) {
	a, err := parseAvatarJSON(definition)
	if err != nil {
		return AvatarItem{}, err
	}
	return chosenAvatarItem(a), nil
}

// SetAssistantAvatarJSON saves a proposal for the given active assistant, not an identity from the proposal.
func (rt *Runtime) SetAssistantAvatarJSON(ctx context.Context, assistantID, definition string) error {
	if err := ValidateAvatarJSON(definition); err != nil {
		return err
	}
	return rt.saveAvatarDefinition(ctx, assistantID, definition)
}

const (
	customAvatarShape = "custom"
	maxAvatarBytes    = 8192 // also the validate_avatar argument limit
)

func parseAvatarJSON(definition string) (AssistantAvatar, error) {
	if len(definition) > maxAvatarBytes {
		return AssistantAvatar{}, avatarInput("definition", "use at most 8192 bytes")
	}
	return decodeAvatarJSON(definition)
}

func decodeAvatarJSON(definition string) (AssistantAvatar, error) {
	// Inspect the discriminator before decoding with the exact fields for each form.
	var object map[string]jsontext.Value
	if err := json.Unmarshal([]byte(definition), &object); err != nil || object == nil {
		return AssistantAvatar{}, avatarInput("definition", "expected a JSON object with unique fields")
	}
	if _, preset := object["shape"]; preset {
		var p struct {
			Shape    string `json:"shape"`
			Material string `json:"material"`
			Color    string `json:"color"`
		}
		if err := json.Unmarshal([]byte(definition), &p, json.RejectUnknownMembers(true)); err != nil {
			return AssistantAvatar{}, avatarInput("definition", "a preset must contain only shape, material and color strings")
		}
		a := AssistantAvatar{Shape: p.Shape, Material: p.Material, Color: p.Color}
		return a, validateAvatar(a)
	}
	if _, versioned := object["version"]; versioned {
		return parseAvatarV2(definition)
	}
	var p struct {
		Name jsontext.Value      `json:"name"`
		Body *history.AvatarBody `json:"body"`
		Eyes *struct {
			X       *float64 `json:"x"`
			Y       *float64 `json:"y"`
			Spacing *float64 `json:"spacing"`
			Scale   *float64 `json:"scale"`
		} `json:"eyes"`
		Material string `json:"material"`
		Color    string `json:"color"`
	}
	if err := json.Unmarshal([]byte(definition), &p, json.RejectUnknownMembers(true)); err != nil {
		return AssistantAvatar{}, avatarInput("definition", "a custom proposal must contain only name, body.path, eyes (x, y, spacing, scale), material and color, with the expected types")
	}
	if p.Body == nil || p.Eyes == nil || p.Eyes.X == nil || p.Eyes.Y == nil || p.Eyes.Spacing == nil || p.Eyes.Scale == nil {
		return AssistantAvatar{}, avatarInput("definition", "custom avatars require body.path and all four numeric eyes fields")
	}
	name := "Custom"
	if p.Name != nil {
		if p.Name.Kind() != '"' || json.Unmarshal(p.Name, &name) != nil {
			return AssistantAvatar{}, avatarInput("name", "must be a string when provided")
		}
	}
	a := AssistantAvatar{
		Shape: customAvatarShape, Material: p.Material, Color: p.Color,
		Custom: &history.CustomAvatar{Name: name, Body: *p.Body, Eyes: history.AvatarEyes{
			X: *p.Eyes.X, Y: *p.Eyes.Y, Spacing: *p.Eyes.Spacing, Scale: *p.Eyes.Scale,
		}},
	}
	return a, validateAvatar(a)
}

func parseAvatarV2(definition string) (AssistantAvatar, error) {
	// Decoding would treat null like an absent field, which the renderer does not.
	if hasJSONNull(definition) {
		return AssistantAvatar{}, avatarInput("definition", "omit optional fields instead of using null")
	}
	var p struct {
		history.CustomAvatar
		Material *string `json:"material"`
		Color    *string `json:"color"`
	}
	if err := json.Unmarshal([]byte(definition), &p, json.RejectUnknownMembers(true)); err != nil {
		return AssistantAvatar{}, avatarInput("definition", "a version 2 avatar must contain only version, id, name, body.path, eyes (x, y, spacing, scale), palette, features (id, path, fill, raise), mouth (x, y, width), material and color, with the expected types")
	}
	a := AssistantAvatar{Shape: customAvatarShape, Material: "soft", Color: "#8e8e93", Custom: &p.CustomAvatar}
	if p.AvatarDetails != nil && avatarHex.MatchString(p.Palette["body"]) {
		a.Color = longAvatarHex(p.Palette["body"])
	}
	if p.Material != nil {
		a.Material = *p.Material
	}
	if p.Color != nil {
		a.Color = *p.Color
	}
	return a, validateAvatar(a)
}

func hasJSONNull(definition string) bool {
	d := jsontext.NewDecoder(strings.NewReader(definition))
	for {
		token, err := d.ReadToken()
		if err != nil {
			return false
		}
		if token.Kind() == 'n' {
			return true
		}
	}
}

func avatarInput(field, message string) error {
	return &inference.InputError{Field: field, Message: message}
}

func validateCustomAvatar(a history.CustomAvatar) error {
	if strings.TrimSpace(a.Name) == "" || utf8.RuneCountInString(a.Name) > 40 || strings.ContainsAny(a.Name, "<>") || strings.ContainsFunc(a.Name, unicode.IsControl) {
		return avatarInput("name", "use 1–40 printable characters without < or >")
	}
	switch {
	case a.Version != 0 && a.Version != 2:
		return avatarInput("version", "must be 2")
	case a.Version == 0 && (a.ID != "" || a.AvatarDetails != nil):
		return avatarInput("version", "id, palette, features and mouth need version 2")
	case a.Version == 2 && !avatarSlug.MatchString(a.ID):
		return avatarInput("id", avatarSlugRule)
	}
	e := a.Eyes
	// These ranges and the eye envelope are shared by both bot-mascot versions.
	if !(e.Scale >= 0.6 && e.Scale <= 1.8) {
		return avatarInput("eyes.scale", "use a scale from 0.6 to 1.8")
	}
	if !(e.Spacing >= 7*e.Scale && e.Spacing <= 40) {
		return avatarInput("eyes.spacing", "use at least 7 times the scale and at most 40")
	}
	if !(e.X >= 6 && e.X <= 94 && e.Y >= 6 && e.Y <= 94) {
		return avatarInput("eyes", "place the eyes inside the silhouette")
	}
	p, err := avatarSilhouette(a)
	if err != nil {
		return err
	}
	if !p.hasBody() {
		return avatarInput("body.path", "use a silhouette at least 40 by 14 units (in either orientation) with at least 600 square units of fill")
	}
	if !p.fitsEyes(e) {
		return avatarInput("eyes", "both eyes must fit inside the silhouette with 1.2 units of clearance; move them, reduce spacing or reduce scale")
	}
	if a.AvatarDetails != nil {
		return validateAvatarDetails(*a.AvatarDetails, p)
	}
	return nil
}

func avatarSilhouette(a history.CustomAvatar) (avatarPolygons, error) {
	if a.Version != 2 {
		p, err := flattenAvatarPath(a.Body.Path)
		return avatarPolygons{p}, err
	}
	p, err := flattenAvatarOutlines("body.path", a.Body.Path)
	if err != nil {
		return nil, err
	}
	if low, high := p.bounds(); len(p) > 0 && (!low.safe() || !high.safe()) {
		return nil, avatarInput("body.path", "the silhouette must stay within 6–94 on both axes")
	}
	return p, nil
}

type avatarPoint struct{ x, y float64 }
type avatarPolygon []avatarPoint

// avatarPolygons are the subpaths of one shape, filled together by the nonzero rule.
type avatarPolygons []avatarPolygon

type avatarPathReader string

func (s *avatarPathReader) trim() { *s = avatarPathReader(strings.TrimLeft(string(*s), " \t\r\n\v\f")) }

var avatarPathNumber = regexp.MustCompile(`^[+-]?(?:[0-9]+\.?[0-9]*|\.[0-9]+)(?:[eE][+-]?[0-9]+)?`)

func (s *avatarPathReader) number(allowComma bool) (float64, bool) {
	s.trim()
	if allowComma && len(*s) > 0 && (*s)[0] == ',' {
		*s = (*s)[1:]
		s.trim()
	}
	token := avatarPathNumber.FindString(string(*s))
	if token == "" {
		return 0, false
	}
	*s = (*s)[len(token):]
	n, err := strconv.ParseFloat(token, 64)
	// The renderer permits bounded controls outside the safe area, such as x=5 in the spec example.
	return n, err == nil && n >= -20 && n <= 120
}

func flattenAvatarPath(path string) (avatarPolygon, error) {
	if len(path) > 4096 {
		return nil, avatarInput("body.path", "use at most 4096 bytes")
	}
	s := avatarPathReader(path)
	var polygon avatarPolygon
	var repeat byte
	for count := 1; count <= 128; count++ {
		s.trim()
		if len(s) == 0 {
			break
		}
		cmd, explicit := avatarPathCommand(s[0], repeat)
		if explicit {
			s = s[1:]
		}
		if cmd == 'Z' {
			s.trim()
			if len(s) == 0 && len(polygon) >= 3 {
				return polygon, nil
			}
			break
		}
		points := avatarCommandPoints(cmd, len(polygon) == 0)
		if points == 0 {
			break
		}
		var controls [3]avatarPoint
		for i := range points {
			x, okX := s.number(!explicit || i > 0)
			y, okY := s.number(true)
			if !okX || !okY {
				return nil, avatarInput("body.path", "expected bounded numeric coordinates after a path command")
			}
			controls[i] = avatarPoint{x, y}
		}
		var safe bool
		polygon, safe = polygon.appendCommand(controls[:points])
		if !safe {
			return nil, avatarInput("body.path", "the silhouette must stay within 6–94 on both axes")
		}
		repeat = cmd
		if cmd == 'M' {
			repeat = 'L'
		}
	}
	return nil, avatarInput("body.path", "use one explicitly closed M/L/Q/C/Z silhouette with at most 128 commands")
}

func avatarPathCommand(next, repeat byte) (byte, bool) {
	switch next {
	case 'M', 'L', 'Q', 'C', 'Z':
		return next, true
	default:
		return repeat, false
	}
}

func avatarCommandPoints(cmd byte, first bool) int {
	if first && cmd == 'M' {
		return 1
	}
	if first {
		return 0
	}
	switch cmd {
	case 'L':
		return 1
	case 'Q':
		return 2
	case 'C':
		return 3
	default:
		return 0
	}
}

func (p avatarPoint) safe() bool {
	return p.x >= 6 && p.x <= 94 && p.y >= 6 && p.y <= 94
}

func (p avatarPolygon) appendCommand(controls []avatarPoint) (avatarPolygon, bool) {
	end := controls[len(controls)-1]
	if !end.safe() {
		return p, false
	}
	if len(controls) == 1 {
		return append(p, end), true
	}
	start := p[len(p)-1]
	// Check curve extrema before tessellation so a small excursion between samples is still refused.
	if !safeAvatarCurve(start, controls) {
		return p, false
	}
	const steps = 64
	for k := 1; k < steps; k++ {
		p = append(p, avatarCurvePoint(start, controls, float64(k)/steps))
	}
	return append(p, end), true
}

func avatarCurvePoint(start avatarPoint, controls []avatarPoint, t float64) avatarPoint {
	// De Casteljau evaluation handles both quadratic and cubic segments.
	points := [4]avatarPoint{start}
	copy(points[1:], controls)
	for n := len(controls); n > 0; n-- {
		for i := range n {
			a, b := points[i], points[i+1]
			points[i] = avatarPoint{a.x + t*(b.x-a.x), a.y + t*(b.y-a.y)}
		}
	}
	return points[0]
}

func safeAvatarCurve(start avatarPoint, controls []avatarPoint) bool {
	// If the control hull is already safe, so is the entire curve.
	if slices.ContainsFunc(controls, func(p avatarPoint) bool { return !p.safe() }) {
		end := controls[len(controls)-1]
		q, r := controls[0], controls[1]
		tx := avatarExtrema(start.x, q.x, r.x, end.x, len(controls) == 3)
		ty := avatarExtrema(start.y, q.y, r.y, end.y, len(controls) == 3)
		for _, t := range [4]float64{tx[0], tx[1], ty[0], ty[1]} {
			if t > 0 && t < 1 && !avatarCurvePoint(start, controls, t).safe() {
				return false
			}
		}
	}
	return true
}

func avatarExtrema(p, q, r, s float64, cubic bool) [2]float64 {
	// Roots of the derivative in the open unit interval are potential extrema.
	c, b := q-p, p-2*q+r
	if !cubic {
		return [2]float64{-c / b}
	}
	a := s - 3*r + 3*q - p
	b *= 2
	if math.Abs(a) < 1e-12 {
		return [2]float64{-c / b}
	}
	d := b*b - 4*a*c
	if d < 0 {
		return [2]float64{}
	}
	root := math.Sqrt(d)
	return [2]float64{(-b + root) / (2 * a), (-b - root) / (2 * a)}
}

func (p avatarPolygons) bounds() (low, high avatarPoint) {
	low, high = avatarPoint{math.Inf(1), math.Inf(1)}, avatarPoint{math.Inf(-1), math.Inf(-1)}
	for _, polygon := range p {
		for _, a := range polygon {
			low = avatarPoint{min(low.x, a.x), min(low.y, a.y)}
			high = avatarPoint{max(high.x, a.x), max(high.y, a.y)}
		}
	}
	return low, high
}

func (p avatarPolygons) hasBody() bool {
	low, high := p.bounds()
	w, h := high.x-low.x, high.y-low.y
	return min(w, h) >= 14 && max(w, h) >= 40 && p.hasFill(low, high)
}

func (p avatarPolygons) hasFill(low, high avatarPoint) bool {
	// Count occupied unit cells using the same nonzero fill rule and grid as bot-mascot.
	// Sum crossings across each row instead of testing every cell against every edge.
	type crossing struct {
		x         float64
		direction int
	}
	var hits []crossing
	area := 0
	for y := math.Floor(low.y) + 0.5; y < high.y; y++ {
		hits = hits[:0]
		for a, b := range p.edges() {
			if (a.y > y) != (b.y > y) {
				direction := 1
				if a.y > b.y {
					direction = -1
				}
				hits = append(hits, crossing{a.x + (y-a.y)*(b.x-a.x)/(b.y-a.y), direction})
			}
		}
		slices.SortFunc(hits, func(a, b crossing) int { return cmp.Compare(a.x, b.x) })
		winding, next := 0, 0
		for x := math.Floor(low.x) + 0.5; x < high.x; x++ {
			for next < len(hits) && hits[next].x < x {
				winding += hits[next].direction
				next++
			}
			if winding != 0 {
				area++
			}
		}
		if area >= 600 {
			return true
		}
	}
	return false
}

func (p avatarPolygons) edges() iter.Seq2[avatarPoint, avatarPoint] {
	return func(yield func(avatarPoint, avatarPoint) bool) {
		for _, polygon := range p {
			for i, a := range polygon {
				if !yield(a, polygon[(i+1)%len(polygon)]) {
					return
				}
			}
		}
	}
}

func (p avatarPolygons) contains(x, y float64) bool {
	winding := 0
	for a, b := range p.edges() {
		side := (b.x-a.x)*(y-a.y) - (x-a.x)*(b.y-a.y)
		switch {
		case a.y <= y && b.y > y && side > 0:
			winding++
		case b.y <= y && a.y > y && side < 0:
			winding--
		}
	}
	return winding != 0
}

func (p avatarPolygons) fitsEyes(e history.AvatarEyes) bool {
	const margin = 1.2
	hw, straight := 2*e.Scale+margin, 3.5*e.Scale
	for _, x := range [2]float64{e.X - e.Spacing/2, e.X + e.Spacing/2} {
		if !p.contains(x, e.Y) {
			return false
		}
		for k := range 16 {
			sin, cos := math.Sincos(float64(k) * math.Pi / 8)
			y := e.Y + hw*sin
			if k != 0 {
				y += math.Copysign(straight, sin)
			}
			if !p.contains(x+hw*cos, y) {
				return false
			}
		}
		for _, f := range [3]float64{-0.5, 0, 0.5} {
			y := e.Y + f*straight
			if !p.contains(x-hw, y) || !p.contains(x+hw, y) {
				return false
			}
		}
	}
	return true
}

// The version 2 rules below follow validate.rs and path.rs of the pinned bot-mascot renderer.

const avatarSlugRule = "use a lowercase slug of 1–40 characters (a-z, 0-9 and inner -)"

var (
	avatarSlug = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,38}[a-z0-9])?$`)
	avatarHex  = regexp.MustCompile(`^#(?:[0-9a-fA-F]{3}|[0-9a-fA-F]{6})$`)
)

// longAvatarHex turns a palette color into the #rrggbb form of a render color.
func longAvatarHex(color string) string {
	if len(color) == 4 {
		color = string([]byte{'#', color[1], color[1], color[2], color[2], color[3], color[3]})
	}
	return strings.ToLower(color)
}

func validateAvatarDetails(d history.AvatarDetails, body avatarPolygons) error {
	if len(d.Palette) > 8 {
		return avatarInput("palette", "use at most 8 colors")
	}
	for name, color := range d.Palette {
		if !avatarSlug.MatchString(name) {
			return avatarInput("palette", "name each color with a lowercase slug of 1–40 characters (a-z, 0-9 and inner -)")
		}
		if !avatarHex.MatchString(color) {
			return avatarInput("palette."+name, "use a hex color such as #8a5a3c")
		}
	}
	if len(d.Features) > 12 {
		return avatarInput("features", "use at most 12 features")
	}
	ids, pathBytes := make(map[string]bool, len(d.Features)), 0
	for i, f := range d.Features {
		at := fmt.Sprintf("features[%d]", i)
		if ids[f.ID] {
			return avatarInput(at+".id", "is already used by another feature")
		}
		ids[f.ID] = true
		if _, named := d.Palette[f.Fill]; !named && f.Fill != "body" {
			return avatarInput(at+".fill", `use a palette name or "body"`)
		}
		if err := validateAvatarFeature(at, f, body); err != nil {
			return err
		}
		pathBytes += len(f.Path)
	}
	if pathBytes > maxAvatarPathBytes {
		return avatarInput("features", "feature paths may add up to at most 6000 bytes")
	}
	if d.Mouth != nil {
		return validateAvatarMouth(*d.Mouth, body)
	}
	return nil
}

func validateAvatarFeature(at string, f history.AvatarFeature, body avatarPolygons) error {
	if !avatarSlug.MatchString(f.ID) {
		return avatarInput(at+".id", avatarSlugRule)
	}
	if f.Raise != nil && !(*f.Raise >= 0 && *f.Raise <= 8) {
		return avatarInput(at+".raise", "use a number from 0 to 8")
	}
	outlines, err := flattenAvatarOutlines(at+".path", f.Path)
	if err != nil {
		return err
	}
	for _, outline := range outlines {
		low, high := avatarPolygons{outline}.bounds()
		if min(high.x-low.x, high.y-low.y) < 1.5 {
			return avatarInput(at+".path", "every outline must be at least 1.5 units wide and high")
		}
		if !body.carries(outline) {
			return avatarInput(at+".path", "features must lie on the body; add anything that changes the silhouette to body.path")
		}
	}
	return nil
}

func validateAvatarMouth(m history.AvatarMouth, body avatarPolygons) error {
	if !(m.Width >= 5 && m.Width <= 40) {
		return avatarInput("mouth.width", "use a width from 5 to 40")
	}
	// Both looks: resting, and wide open.
	if !body.carries(avatarMouthOutline(m, 0.2*m.Width, 0)) || !body.carries(avatarMouthOutline(m, 0.06*m.Width, 0.42*m.Width)) {
		return avatarInput("mouth", "the mouth must stay on the body when it opens, about 0.6 times its width downward; make it narrower or move it inward")
	}
	return nil
}

// avatarMouthOutline traces the lower lip and then the upper one, with rounded corners.
func avatarMouthOutline(m history.AvatarMouth, sag, open float64) avatarPolygon {
	const steps, corner = 20, 6
	half, r := m.Width/2, min(max(0.16*m.Width, 1.6), 2.8)/2
	// lip returns a point on a lip, u from -1 to 1 between the corners, and the normal there.
	lip := func(u, open float64) (at, normal avatarPoint) {
		slope := -(2*sag*u + 4*open*u*u*u) / half
		length := math.Hypot(slope, 1)
		return avatarPoint{m.X + half*u, m.Y + sag*(1-u*u) + open*(1-u*u*u*u)}, avatarPoint{-slope / length, 1 / length}
	}
	var out avatarPolygon
	for _, side := range [2]struct{ sign, open, other float64 }{{1, open, 0}, {-1, 0, open}} {
		for k := range steps + 1 {
			at, n := lip(-side.sign*math.Cos(math.Pi*float64(k)/steps), side.open)
			out = append(out, avatarPoint{at.x + side.sign*r*n.x, at.y + side.sign*r*n.y})
		}
		at, n := lip(side.sign, side.open)
		_, next := lip(side.sign, side.other)
		from, to := math.Atan2(side.sign*n.y, side.sign*n.x), math.Atan2(-side.sign*next.y, -side.sign*next.x)
		if to > from {
			to -= 2 * math.Pi
		}
		for k := 1; k < corner; k++ {
			sin, cos := math.Sincos(from + (to-from)*float64(k)/corner)
			out = append(out, avatarPoint{at.x + r*cos, at.y + r*sin})
		}
	}
	return out
}

// carries reports whether an outline lies on the body. It may cross the edge by one unit, so it can trace it.
func (p avatarPolygons) carries(outline avatarPolygon) bool {
	return !slices.ContainsFunc(outline, func(a avatarPoint) bool {
		return !p.contains(a.x, a.y) && !p.edgeWithin(a, 1)
	})
}

func (p avatarPolygons) edgeWithin(at avatarPoint, limit float64) bool {
	for a, b := range p.edges() {
		dx, dy := b.x-a.x, b.y-a.y
		t := 0.0
		if length := dx*dx + dy*dy; length > 0 {
			t = min(max(((at.x-a.x)*dx+(at.y-a.y)*dy)/length, 0), 1)
		}
		if math.Hypot(at.x-a.x-t*dx, at.y-a.y-t*dy) <= limit {
			return true
		}
	}
	return false
}

const (
	maxAvatarPathBytes = 6000
	maxAvatarSegments  = 400
	maxAvatarSubpaths  = 16
	// avatarFlatness is the largest gap between a curve and the polygon that stands for it.
	avatarFlatness = 0.02
)

// avatarPen draws a version 2 path, flattening each curve as it goes.
type avatarPen struct {
	done               avatarPolygons
	outline            avatarPolygon // the open subpath
	at, start          avatarPoint
	control            avatarPoint // the last control point, for S and T
	degree             int         // of the last curve; 0 after any other command
	segments, subpaths int
}

// flattenAvatarOutlines reads the renderer's full path grammar: any number of M L H V C S Q T A Z subpaths.
func flattenAvatarOutlines(field, path string) (avatarPolygons, error) {
	if len(path) > maxAvatarPathBytes {
		return nil, avatarInput(field, "use at most 6000 bytes")
	}
	var pen avatarPen
	var cmd byte
	for rest := avatarSeparators(path); rest != ""; rest = avatarSeparators(rest) {
		if strings.IndexByte("MmLlHhVvCcSsQqTtAaZz", rest[0]) >= 0 {
			cmd, rest = rest[0], rest[1:]
		} else if cmd == 0 || cmd == 'Z' || cmd == 'z' {
			return nil, avatarInput(field, "expected a path command (M L H V C S Q T A Z)")
		}
		up := cmd &^ 0x20
		args, tail, ok := avatarArguments(rest, up)
		if !ok {
			return nil, avatarInput(field, fmt.Sprintf("command %c has missing or malformed numbers", cmd))
		}
		rest = tail
		if len(pen.outline) == 0 && up != 'M' {
			return nil, avatarInput(field, "start every subpath with M")
		}
		var origin avatarPoint
		if cmd != up {
			origin = pen.at
		}
		if !pen.draw(up, args, origin) {
			return nil, avatarInput(field, "coordinates must stay within -20–120, arc radii within 0–120 and arc flags must be a separate 0 or 1")
		}
		if up == 'M' {
			cmd-- // further pairs after a move are lines, M to L and m to l
		}
		if pen.segments > maxAvatarSegments || pen.subpaths > maxAvatarSubpaths {
			return nil, avatarInput(field, "use at most 400 segments and 16 subpaths")
		}
	}
	pen.close()
	if pen.subpaths == 0 || pen.segments > maxAvatarSegments {
		return nil, avatarInput(field, "use 1–400 segments")
	}
	return pen.done, nil
}

func avatarSeparators(s string) string { return strings.TrimLeft(s, " \t\r\n\f,") }

func avatarArguments(s string, up byte) (args [7]float64, rest string, ok bool) {
	count := map[byte]int{'M': 2, 'L': 2, 'T': 2, 'H': 1, 'V': 1, 'S': 4, 'Q': 4, 'C': 6, 'A': 7}[up]
	for i := range count {
		s = avatarSeparators(s)
		token := avatarPathNumber.FindString(s)
		n, err := strconv.ParseFloat(token, 64)
		if err != nil {
			return args, s, false
		}
		args[i], s = n, s[len(token):]
	}
	return args, s, true
}

// draw applies one absolute command, or a relative one from origin. It reports false for numbers out of range.
func (p *avatarPen) draw(up byte, args [7]float64, origin avatarPoint) bool {
	point := func(i int) avatarPoint { return avatarPoint{origin.x + args[i], origin.y + args[i+1]} }
	switch up {
	case 'M':
		p.close()
		p.start = point(0)
		p.subpaths++
		return p.line(p.start)
	case 'L':
		return p.line(point(0))
	case 'H':
		return p.line(avatarPoint{origin.x + args[0], p.at.y})
	case 'V':
		return p.line(avatarPoint{p.at.x, origin.y + args[0]})
	case 'C':
		return p.curve(point(0), point(2), point(4))
	case 'S':
		return p.curve(p.reflected(3), point(0), point(2))
	case 'Q':
		return p.curve(point(0), point(2))
	case 'T':
		return p.curve(p.reflected(2), point(0))
	case 'A':
		return p.arc(args, point(5))
	default:
		p.close()
		return true
	}
}

func (p *avatarPen) close() {
	if len(p.outline) == 0 {
		return
	}
	// Fewer than three points enclose nothing.
	if len(p.outline) >= 3 {
		p.done = append(p.done, p.outline)
	}
	p.outline, p.at, p.degree = nil, p.start, 0
	p.segments++
}

func (p *avatarPen) line(to avatarPoint) bool {
	p.outline = append(p.outline, to)
	p.at, p.degree = to, 0
	p.segments++
	return to.drawable()
}

func (p *avatarPen) reflected(degree int) avatarPoint {
	if p.degree != degree {
		return p.at
	}
	return avatarPoint{2*p.at.x - p.control.x, 2*p.at.y - p.control.y}
}

func (p *avatarPen) curve(controls ...avatarPoint) bool {
	if slices.ContainsFunc(controls, func(a avatarPoint) bool { return !a.drawable() }) {
		return false
	}
	bend, before := 0.0, p.at
	for i, a := range controls[:len(controls)-1] {
		after := controls[i+1]
		bend = max(bend, math.Hypot(before.x-2*a.x+after.x, before.y-2*a.y+after.y))
		before = a
	}
	degree := len(controls)
	steps := min(max(math.Ceil(math.Sqrt(float64(degree*(degree-1))/8*bend/avatarFlatness)), 2), 128)
	for k := 1.0; k <= steps; k++ {
		p.outline = append(p.outline, avatarCurvePoint(p.at, controls, k/steps))
	}
	p.at, p.control, p.degree = controls[degree-1], controls[degree-2], degree
	p.segments++
	return true
}

// arc follows the SVG endpoint-to-center conversion.
func (p *avatarPen) arc(args [7]float64, to avatarPoint) bool {
	rx, ry, large, sweep := args[0], args[1], args[3], args[4]
	flags := (large == 0 || large == 1) && (sweep == 0 || sweep == 1)
	if !flags || !to.drawable() || !(rx >= 0 && rx <= 120 && ry >= 0 && ry <= 120) {
		return false
	}
	from := p.at
	// The renderer rounds radii, so a vanishing one is a straight line there too.
	if min(rx, ry) < 0.001 || from == to {
		return p.line(to)
	}
	sin, cos := math.Sincos(args[2] * math.Pi / 180)
	dx, dy := (from.x-to.x)/2, (from.y-to.y)/2
	// Work on the unit circle: a is the start and -a the end, before centering.
	a := avatarPoint{(cos*dx + sin*dy) / rx, (cos*dy - sin*dx) / ry}
	length := math.Hypot(a.x, a.y)
	if length > 1 {
		rx, ry, a = rx*length, ry*length, avatarPoint{a.x / length, a.y / length}
		length = 1
	}
	offset := math.Sqrt(max(1-length*length, 0)) / length
	if large == sweep {
		offset = -offset
	}
	center := avatarPoint{offset * a.y, -offset * a.x}
	first := math.Atan2(a.y-center.y, a.x-center.x)
	turn := math.Atan2(-a.y-center.y, -a.x-center.x) - first
	if sweep == 1 && turn < 0 {
		turn += 2 * math.Pi
	} else if sweep == 0 && turn > 0 {
		turn -= 2 * math.Pi
	}
	steps := min(max(math.Ceil(math.Abs(turn)/(2*math.Acos(max(1-avatarFlatness/max(rx, ry), -1)))), 4), 256)
	for k := 1.0; k < steps; k++ {
		s, c := math.Sincos(first + turn*k/steps)
		x, y := rx*(c+center.x), ry*(s+center.y)
		p.outline = append(p.outline, avatarPoint{cos*x - sin*y + (from.x+to.x)/2, sin*x + cos*y + (from.y+to.y)/2})
	}
	return p.line(to)
}

func (p avatarPoint) drawable() bool {
	return p.x >= -20 && p.x <= 120 && p.y >= -20 && p.y <= 120
}
