package engine

import (
	"time"

	"github.com/adnair2024/beacon/internal/effect"
	"github.com/adnair2024/beacon/internal/govee"
)

// Over the cloud API an effect can't be a stream of frames, so "pulse" and
// "breathe" are a staircase of brightness steps: one change every AnimStep,
// which is one request per step (segments sharing a brightness go together).
// The steps are anchored to the wall clock, so no state is kept between them.
const (
	AnimStep = 2 * time.Second
	animDim  = 30 // brightness % at the dim end of a breath
	// A pulse is shallower, so the lit part of a bar never sinks to the level of
	// its dimmed tail.
	pulseDim = 50
)

func animStep(now time.Time) int64 { return now.UnixNano() / int64(AnimStep) }

// animScale is the brightness percent effect k wants at now (animDim..100);
// ok is false for effects that aren't stepped this way.
func animScale(now time.Time, k effect.Kind) (pct int, ok bool) {
	n := animStep(now)
	switch k {
	case effect.Pulse: // alternate full and dim
		if n%2 == 1 {
			return pulseDim, true
		}
		return 100, true
	case effect.Breathe: // four steps per breath: dim, half, full, half
		half := (animDim + 100) / 2
		return [4]int{animDim, half, 100, half}[n%4], true
	}
	return 0, false
}

// animate applies the layer's pulse or breathe to its brightness. A layer with
// segments only animates the segments that are lit at full brightness, so a
// dimmed or paused part of a bar stays as it is; a layer without segments
// animates the whole strip.
func animate(now time.Time, l Layer) Layer {
	pct, ok := animScale(now, l.Effect)
	if !ok {
		return l
	}
	st := l.State
	if len(st.Segments) > 0 {
		segs := make([]govee.Segment, len(st.Segments))
		copy(segs, st.Segments)
		for i := range segs {
			if segs[i].Brightness >= 100 {
				segs[i].Brightness = max(1, segs[i].Brightness*pct/100)
			}
		}
		st.Segments = segs
	} else {
		b := st.Brightness
		if b == 0 {
			b = 100
		}
		st.Brightness = max(1, b*pct/100)
	}
	l.State = st
	return l
}

// nextAnimStep is the start of the next step after now.
func nextAnimStep(now time.Time) time.Time {
	return time.Unix(0, (animStep(now)+1)*int64(AnimStep))
}

// animating reports whether a layer that is currently showing would change on
// the next step, so the loop knows to wake for it.
func animating(now time.Time, in Inputs) bool {
	if l, ok := in.Claude.Layers[in.Claude.Status]; ok && in.Claude.Status == "working" && in.Claude.Mode != "accent" {
		if _, ok := animScale(now, l.Effect); ok {
			return true
		}
	}
	if p := in.Pomo; p != nil && !p.Boundary.IsZero() {
		if _, ok := animScale(now, p.Layer.Effect); ok {
			return true
		}
	}
	return false
}
