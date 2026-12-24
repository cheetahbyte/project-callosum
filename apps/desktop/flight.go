package main

import (
	"math"
	"time"
)

// pose is a moment of the panel growing out of its menu bar icon, or going back.
type pose struct {
	scale   float64 // of the card, about the icon and the card's top edge
	card    float64 // the card's opacity
	travel  float64 // how far the face is from the icon (0) to its place in the card (1)
	size    float64 // how far the face grew from the icon's size (0) to its own (1)
	color   float64 // from the icon's outline (0) to the face in color (1)
	chevron float64
	name    float64
}

const (
	arriveTime = 560 * time.Millisecond
	leaveTime  = 380 * time.Millisecond
	fadeTime   = 150 * time.Millisecond // all there is with Reduce Motion
	fadeStep   = time.Millisecond
)

var (
	atRest = pose{scale: 1, card: 1, travel: 1, size: 1, color: 1, chevron: 1, name: 1}

	settle  = bezier(0.22, 1, 0.36, 1)
	easeOut = bezier(0, 0, 0.58, 1)
	ease    = bezier(0.25, 0.1, 0.25, 1)
)

// bezier is CSS's cubic-bezier easing.
func bezier(x1, y1, x2, y2 float64) func(float64) float64 {
	at := func(a, b, u float64) float64 { return 3*(1-u)*(1-u)*u*a + 3*(1-u)*u*u*b + u*u*u }
	return func(x float64) float64 {
		if x <= 0 || x >= 1 {
			return min(max(x, 0), 1)
		}
		low, high := 0.0, 1.0
		for range 24 {
			if mid := (low + high) / 2; at(x1, x2, mid) < x {
				low = mid
			} else {
				high = mid
			}
		}
		return at(y1, y2, low)
	}
}

// spring is a critically damped one that takes about response to arrive.
func spring(at, response float64) float64 {
	w := 2 * math.Pi / response * max(at, 0)
	return 1 - math.Exp(-w)*(1+w)
}

func ramp(at, from, to float64) float64 { return min(max((at-from)/(to-from), 0), 1) }

func mix(from, to, at float64) float64 { return from + (to-from)*at }

// arriving and leaving were fitted to a 60 fps recording of the menu bar chat
// of the Codex app. The curves follow its card within 1% of its size.
func arriving(after time.Duration) pose {
	if after >= arriveTime {
		return atRest
	}
	t := after.Seconds()
	way := easeOut((t + 0.014) / 0.28)
	return pose{
		scale: mix(0.1, 1, settle((t+0.014)/0.57)), card: ramp(t, 0, 0.075), travel: way, size: way,
		color: ramp(t, 0, 0.057), chevron: ramp(t, 0.075, 0.225), name: ramp(t, 0.105, 0.25),
	}
}

func leaving(after time.Duration) pose {
	if after >= leaveTime {
		return pose{scale: 0.12}
	}
	t := after.Seconds()
	card := 1 - 0.65*ramp(t, 0.066, 0.133) - 0.21*ramp(t, 0.133, 0.183) - 0.14*ramp(t, 0.183, 0.25)
	return pose{
		scale: mix(1, 0.12, spring(t+0.004, 0.27)), card: card, travel: 1 - ease(t/0.38), size: 1 - settle(t/0.39),
		color: 1 - ramp(t, 0.07, 0.133), chevron: 1 - ramp(t, 0, 0.085), name: 1,
	}
}

// turnedBack is where leaving goes on from when the panel had not arrived.
func turnedBack(from pose) time.Duration {
	after := time.Duration(0)
	for after < leaveTime && leaving(after).scale > from.scale {
		after += fadeStep
	}
	return after
}
