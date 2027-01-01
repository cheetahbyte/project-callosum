package tui

import (
	"fmt"
	"math"
	"math/rand/v2"
	"strconv"
	"time"
	"unicode/utf8"
)

// Signal renders the Soma reconnect screen. Its zero value is ready to use.
type Signal struct {
	pointer signalPoint
	seen    bool
	held    bool
	clicks  [6]signalPoint
	next    int
	count   int
}

type signalPoint struct {
	x, y  int
	stamp time.Duration
}

// Pointer records a hover, down, drag, or up at zero-based terminal coordinates.
// Elapsed uses the same clock as Frame.
func (s *Signal) Pointer(x, y int, action string, elapsed time.Duration) {
	switch action {
	case "hover", "up":
		s.held = false
	case "down", "drag":
		s.held = true
	default:
		return
	}
	s.pointer, s.seen = signalPoint{x, y, elapsed}, true
	if action == "down" {
		s.clicks[s.next] = s.pointer
		s.next = (s.next + 1) % len(s.clicks)
		s.count = min(s.count+1, len(s.clicks))
	}
}

type signalRGB [3]int

var (
	signalDim    = signalRGB{48, 57, 84}
	signalFaint  = signalRGB{87, 105, 143}
	signalMuted  = signalRGB{139, 164, 203}
	signalWhite  = signalRGB{243, 248, 255}
	signalSteel  = signalRGB{133, 166, 196}
	signalSilver = signalRGB{184, 199, 212}
	signalMint   = signalRGB{126, 255, 197}

	signalStars = func() (stars [135][3]float64) {
		rng := rand.New(rand.NewPCG(23, 23)) // #nosec G404 -- deterministic visual animation seed, not security-sensitive
		for i := range stars {
			stars[i] = [3]float64{rng.Float64(), rng.Float64(), 6 * rng.Float64()}
		}
		return stars
	}()
)

const (
	signalClear   = "\x1b[2J"
	signalResolve = 1100 * time.Millisecond
	signalRipple  = 1.8 // seconds
)

var braille = [2][4]byte{{1, 2, 4, 64}, {8, 16, 32, 128}}

type signalCell struct {
	x, y  int
	bits  byte
	light float64
}

// Frame returns an absolute-positioned ANSI repaint without terminal mode changes.
// A negative success means waiting; otherwise it is the time since reconnection.
func (s *Signal) Frame(width, height int, elapsed, success time.Duration) string { //nolint:gocognit // legacy state machine kept intact
	if width <= 0 || height <= 0 {
		return signalClear
	}
	cx, cy := width/2, height/2-2
	span := max(4, min(40, cx-12))
	rad := max(2, min(9, float64(span)*.25, float64(height-12)*.48))
	t := max(0, elapsed.Seconds())
	progress, resolve := 0.0, 0.0
	if success >= 0 {
		progress = min(1, float64(success)/float64(signalResolve))
		resolve = progress * progress * (3 - 2*progress)
		// Ease the simulation clock to a stop while the bridge straightens.
		t = max(0, (elapsed-success).Seconds()) + signalResolve.Seconds()*progress*(1-progress/2)
	}

	out := append(make([]byte, 0, 8192), signalClear...)
	put := func(x, y int, text string, color signalRGB) {
		// Leave the rightmost column alone to avoid terminal autowrap.
		if x >= 0 && y >= 0 && y < height && x+utf8.RuneCountInString(text) < width {
			out = append(signalPosition(out, x, y, color), text...)
		}
	}
	label := func(y int, text string, color signalRGB) {
		put(cx-utf8.RuneCountInString(text)/2, y, text, color)
	}
	for _, star := range signalStars {
		flicker := math.Sin(star[2] + t*.65)
		glyph, color := "·", signalDim
		if flicker > .7 {
			color = signalFaint
		}
		if flicker > .98 {
			glyph = "✦"
		}
		put(int(star[0]*float64(width)), int(star[1]*float64(height)), glyph, color)
	}

	// The sparse Braille canvas preserves drawing order without scanning the terminal.
	index := make(map[[2]int]int, 384)
	cells := make([]signalCell, 0, 384)
	dot := func(x, y, light float64) {
		dx, dy := int(math.RoundToEven(x*2)), int(math.RoundToEven(y*2))
		col, row := cx+(dx>>1), cy+(dy>>2)
		if col < 0 || col >= width-1 || row < 0 || row >= height {
			return
		}
		key, bit := [2]int{col, row}, braille[dx&1][dy&3]
		if i, ok := index[key]; ok {
			cells[i].bits |= bit
			cells[i].light = max(cells[i].light, light)
		} else {
			index[key] = len(cells)
			cells = append(cells, signalCell{col, row, bit, light})
		}
	}

	mx, my, force := 0.0, 0.0, 0.0
	if s.seen && elapsed >= s.pointer.stamp && resolve < 1 {
		mx, my = float64(s.pointer.x)-float64(cx), 2*(float64(s.pointer.y)-float64(cy))
		force = 1.0
		if !s.held {
			force = min(1, math.Exp(2-2*(elapsed-s.pointer.stamp).Seconds()))
		}
		force *= 1 - resolve
		if force > .1 {
			r := 1.5 + .45*math.Sin(t*5)
			for i := range 24 {
				sin, cos := math.Sincos(float64(i)*math.Pi/12 + t*2)
				dot(mx+r*cos, my+r*sin, force)
			}
		} else {
			force = 0
		}
	}
	type burst struct{ x, age float64 }
	var bursts [6]burst
	n := 0
	for _, click := range s.clicks[:s.count] {
		age := (elapsed - click.stamp).Seconds()
		if age < 0 || age >= signalRipple || resolve == 1 {
			continue
		}
		x, y := float64(click.x)-float64(cx), 2*(float64(click.y)-float64(cy))
		bursts[n], n = burst{x, age}, n+1
		light := 1.4 * signalSq(1-age/signalRipple) * (1 - resolve)
		for i := range 132 {
			a := float64(i) * math.Pi / 66
			r := age * (18 + 4*math.Sin(7*a)*age)
			sin, cos := math.Sincos(a)
			dot(x+r*cos, y+r*sin, light)
		}
	}

	for _, side := range [...]float64{-1, 1} {
		x0 := float64(span) * side
		breathe := 1 + .055*math.Sin(2*t+side)
		for ring := range 5 {
			bSin, bCos := math.Sincos(t*.45 + float64(ring)*math.Pi/5)
			squash := .34 + .6*signalSq(math.Sin(float64(ring)*2+t*.33))
			for i := range 170 {
				a := float64(i) * math.Pi / 85
				r := rad * (breathe + .035*math.Sin(a*3+t))
				sin, cos := math.Sincos(a)
				x, y := r*cos, r*sin*squash
				dot(x0+x*bCos-y*bSin, x*bSin+y*bCos, .34+.3*math.Cos(a-t+float64(ring)))
			}
		}
		for i := range 80 {
			sin, cos := math.Sincos(float64(i) * math.Pi / 40)
			dot(x0+rad*.22*cos, rad*.22*sin, 1)
		}
	}

	pullWidth := 9.0
	if s.held {
		pullWidth = 12
	}
	for j := range 7 {
		phase := 2 * math.Pi * float64(j) / 7
		pulseAt := math.Mod(t*.31+float64(j)*.013, 1.3) - .15
		baseLight := .17 + .16*(1+math.Sin(phase+t))
		for i := range 4*span + 1 {
			u := float64(i) / float64(4*span)
			x := float64(span) * (2*u - 1)
			envelope := math.Sin(math.Pi * u)
			y := envelope * (rad*.66*math.Sin(7*u-1.6*t+phase) + rad*.24*math.Sin(12*u+1.3*t))
			light := baseLight + math.Exp(-430*signalSq(u-pulseAt))
			if force > 0 {
				pull := force * math.Exp(-signalSq((x-mx)/pullWidth)) * math.Sqrt(envelope)
				if s.held {
					y += pull * (my - y) * .95
				}
				light += pull * .65
			}
			for _, burst := range bursts[:n] {
				light += 1.3 * math.Exp(-signalSq((math.Abs(x-burst.x)-burst.age*53)/4))
			}
			if success >= 0 {
				// A bright pulse travels from the center to both nodes as the waves align.
				flash := 2.4 * (1 - progress) * min(1, progress*20) * math.Exp(-signalSq((math.Abs(2*u-1)-progress*1.6)/.17))
				light = light*(1-resolve) + .62*resolve + flash
				y *= 1 - resolve
			}
			dot(x, y, light)
		}
	}
	for _, c := range cells {
		f := max(0, min(1, .5+float64(c.x-cx)/float64(2*span)))
		color := signalMix(signalMix(signalSteel, signalSilver, f), signalMint, resolve)
		for i, v := range color {
			color[i] = int(min(255, float64(v)*c.light+max(0, c.light-.75)*210))
		}
		out = utf8.AppendRune(signalPosition(out, c.x, c.y, color), 0x2800+rune(c.bits))
	}

	base := cy + int(rad/2) + 2
	put(cx-span-3, base, "A X O N", signalMix(signalSteel, signalMint, resolve))
	put(cx+span-3, base, "S O M A", signalMix(signalSilver, signalMint, resolve))
	if success >= 0 {
		label(base+2, "Reconnected", signalMix(signalWhite, signalMint, resolve))
	} else {
		seconds := max(0, int(elapsed/time.Second))
		label(base+2, "Soma is restarting", signalWhite)
		label(base+3, fmt.Sprintf("Reconnecting  ·  %02d:%02d", seconds/60, seconds%60), signalMuted)
		if height > base+6 {
			label(height-2, "Ctrl+C to cancel", signalFaint)
		}
	}
	return string(append(out, "\x1b[0m"...))
}

func signalSq(x float64) float64 { return x * x }

func signalMix(a, b signalRGB, f float64) (c signalRGB) {
	for i := range c {
		c[i] = int(float64(a[i])*(1-f) + float64(b[i])*f)
	}
	return c
}

func signalPosition(out []byte, x, y int, color signalRGB) []byte {
	out = strconv.AppendInt(append(out, "\x1b["...), int64(y+1), 10)
	out = strconv.AppendInt(append(out, ';'), int64(x+1), 10)
	out = append(out, "H\x1b[38;2"...)
	for _, v := range color {
		out = strconv.AppendInt(append(out, ';'), int64(v), 10)
	}
	return append(out, 'm')
}
