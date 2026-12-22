package runtime

import (
	"cmp"
	"context"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"fmt"
	"hash/fnv"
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
	return rt.saveAssistantAvatar(ctx, assistantID, a)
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

func (rt *Runtime) saveAssistantAvatar(ctx context.Context, assistantID string, a AssistantAvatar) error {
	store, err := rt.openStore(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }()
	return store.SetAssistantAvatar(ctx, assistantID, a)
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

func (rt *Runtime) assistantAvatars(ctx context.Context) (map[string]AssistantAvatar, error) {
	store, err := rt.openStore(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = store.Close() }()
	return store.AssistantAvatars(ctx)
}

func avatarItem(assistantID string, chosen map[string]AssistantAvatar) AvatarItem {
	if a, ok := chosen[assistantID]; ok {
		return AvatarItem{Shape: a.Shape, Material: a.Material, Color: a.Color, Chosen: true, CustomAvatar: a.Custom}
	}
	a := defaultAvatar(assistantID)
	return AvatarItem{Shape: a.Shape, Material: a.Material, Color: a.Color}
}

// Include the current look so a revision can change just one property.
func (rt *Runtime) avatarGuidance(ctx context.Context, id string) (string, error) {
	chosen, err := rt.assistantAvatars(ctx)
	if err != nil {
		return "", err
	}
	look := avatarItem(id, chosen)
	current := fmt.Sprintf(`{"shape":%q,"material":%q,"color":%q}`, look.Shape, look.Material, look.Color)
	if look.CustomAvatar != nil {
		data, encodeErr := json.Marshal(struct {
			*history.CustomAvatar
			Material string `json:"material"`
			Color    string `json:"color"`
		}{CustomAvatar: look.CustomAvatar, Material: look.Material, Color: look.Color})
		if encodeErr != nil {
			return "", encodeErr
		}
		current = string(data)
	}
	const example = `{"name":"Nimbus","body":{"path":"M20 60 Q5 30 35 25 Q50 8 70 25 Q94 25 90 60 Q85 90 50 85 Q15 90 20 60 Z"},"eyes":{"x":50,"y":45,"spacing":18,"scale":1.1},"material":"fluffy","color":"#8b5cf6"}`
	return fmt.Sprintf("Your current avatar definition is %s. When asked to design or revise your avatar, use the validate_avatar tool with string argument `definition` containing the proposed JSON. Correct any errors, then reply with a new fenced avatar block. For an original silhouette:\n"+
		"```avatar\n%s\n```\n"+
		"Name is optional and descriptive, never an identity. Use one closed absolute M/L/Q/C/Z path, within 6–94 on both axes, at most 128 commands and 4096 path bytes. Center the pair at eyes.x and eyes.y; keep both eyes inside the body. Scale is 0.6–1.8; spacing is at least 7 times scale and at most 40.\n"+
		"For a preset instead:\n```avatar\n{\"shape\":\"sprout\",\"material\":\"glass\",\"color\":\"#10b981\"}\n```\n"+
		"Use only the fields shown for each form. Preset shapes: %s. Materials: %s. Color: lowercase #rrggbb. Only the user applies a proposal in chat; never use tools to set it or claim you saved it.",
		current, example, strings.Join(AvatarShapes, ", "), strings.Join(AvatarMaterials, ", ")), nil
}

// ValidateAvatarJSON preflights a preset or custom proposal without opening a store.
// A native renderer still validates the definition before previewing it.
func ValidateAvatarJSON(definition string) error {
	_, err := parseAvatarJSON(definition)
	return err
}

// SetAssistantAvatarJSON saves a proposal for the given active assistant, not an identity from the proposal.
func (rt *Runtime) SetAssistantAvatarJSON(ctx context.Context, assistantID, definition string) error {
	a, err := parseAvatarJSON(definition)
	if err != nil {
		return err
	}
	return rt.saveAssistantAvatar(ctx, assistantID, a)
}

const customAvatarShape = "custom"

func parseAvatarJSON(definition string) (AssistantAvatar, error) {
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

func avatarInput(field, message string) error {
	return &inference.InputError{Field: field, Message: message}
}

func validateCustomAvatar(a history.CustomAvatar) error {
	if strings.TrimSpace(a.Name) == "" || utf8.RuneCountInString(a.Name) > 40 || strings.ContainsAny(a.Name, "<>") || strings.ContainsFunc(a.Name, unicode.IsControl) {
		return avatarInput("name", "use 1–40 printable characters without < or >")
	}
	e := a.Eyes
	// These ranges and the eye envelope are those of bot-mascot v1.
	if !(e.Scale >= 0.6 && e.Scale <= 1.8) {
		return avatarInput("eyes.scale", "use a scale from 0.6 to 1.8")
	}
	if !(e.Spacing >= 7*e.Scale && e.Spacing <= 40) {
		return avatarInput("eyes.spacing", "use at least 7 times the scale and at most 40")
	}
	if !(e.X >= 6 && e.X <= 94 && e.Y >= 6 && e.Y <= 94) {
		return avatarInput("eyes", "place the eyes inside the silhouette")
	}
	p, err := flattenAvatarPath(a.Body.Path)
	if err != nil {
		return err
	}
	if !p.hasBody() {
		return avatarInput("body.path", "use a silhouette at least 40 by 14 units (in either orientation) with at least 600 square units of fill")
	}
	if !p.fitsEyes(e) {
		return avatarInput("eyes", "both eyes must fit inside the silhouette with 1.2 units of clearance; move them, reduce spacing or reduce scale")
	}
	return nil
}

type avatarPoint struct{ x, y float64 }
type avatarPolygon []avatarPoint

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

func (p avatarPolygon) hasBody() bool {
	xmin, ymin, xmax, ymax := 94.0, 94.0, 6.0, 6.0
	for _, a := range p {
		xmin, ymin, xmax, ymax = min(xmin, a.x), min(ymin, a.y), max(xmax, a.x), max(ymax, a.y)
	}
	w, h := xmax-xmin, ymax-ymin
	return min(w, h) >= 14 && max(w, h) >= 40 && p.hasFill(xmin, ymin, xmax, ymax)
}

func (p avatarPolygon) hasFill(xmin, ymin, xmax, ymax float64) bool {
	// Count occupied unit cells using the same nonzero fill rule and grid as bot-mascot.
	// Sum crossings across each row instead of testing every cell against every edge.
	type crossing struct {
		x         float64
		direction int
	}
	hits := make([]crossing, 0, len(p))
	area := 0
	for y := math.Floor(ymin) + 0.5; y < ymax; y++ {
		hits = hits[:0]
		for i, a := range p {
			b := p[(i+1)%len(p)]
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
		for x := math.Floor(xmin) + 0.5; x < xmax; x++ {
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

func (p avatarPolygon) contains(x, y float64) bool {
	winding := 0
	for i, a := range p {
		b := p[(i+1)%len(p)]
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

func (p avatarPolygon) fitsEyes(e history.AvatarEyes) bool {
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
