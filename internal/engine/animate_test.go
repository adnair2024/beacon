package engine

import (
	"testing"
	"time"

	"github.com/adnair2024/beacon/internal/color"
	"github.com/adnair2024/beacon/internal/effect"
	"github.com/adnair2024/beacon/internal/govee"
)

// step returns a time that falls in animation step n.
func step(n int) time.Time { return time.Unix(0, 0).Add(time.Duration(n)*AnimStep + time.Millisecond) }

func TestAnimScaleSteps(t *testing.T) {
	var pulse, breathe []int
	for n := 0; n < 4; n++ {
		p, _ := animScale(step(n), effect.Pulse)
		b, _ := animScale(step(n), effect.Breathe)
		pulse, breathe = append(pulse, p), append(breathe, b)
	}
	if !eq(pulse, []int{100, 50, 100, 50}) || !eq(breathe, []int{30, 65, 100, 65}) {
		t.Fatalf("pulse %v breathe %v", pulse, breathe)
	}
	if _, ok := animScale(step(1), effect.Solid); ok {
		t.Fatal("solid isn't stepped")
	}
}

func TestClaudeBreathesInSplitMode(t *testing.T) {
	orange := color.RGB{R: 255, G: 140}
	in := Inputs{
		Caps: stripCaps(10),
		Claude: Claude{Mode: "split", SplitSegments: 1, Status: "working",
			Layers: map[string]Layer{"working": {State: govee.State{On: true, Brightness: 100, Color: &orange}, Effect: effect.Breathe}}},
	}
	for n, want := range []int{30, 65, 100, 65} {
		r := Resolve(step(n), in)
		if got := r.Layer.State.Segments[0].Brightness; got != want {
			t.Fatalf("step %d: segment 0 at %d, want %d", n, got, want)
		}
	}
	if _, ok := NextChange(step(0), in); !ok {
		t.Fatal("a breathing layer needs a wake-up for the next step")
	}
	in.Claude.Layers["working"] = Layer{State: govee.State{On: true, Brightness: 100, Color: &orange}}
	if got := Resolve(step(0), in).Layer.State.Segments[0].Brightness; got != 100 {
		t.Fatalf("solid stays at full brightness: %d", got)
	}
}

func TestPomodoroTurnsRedInTheLastMinute(t *testing.T) {
	pink, red, blue := color.RGB{R: 255, G: 79, B: 163}, color.RGB{R: 255}, color.RGB{B: 255}
	segs := []govee.Segment{{Index: 0, Color: pink, Brightness: 100}, {Index: 1, Color: blue, Brightness: 20}}
	end := step(0).Add(time.Hour)
	in := Inputs{Caps: stripCaps(2), Pomo: &Pomo{
		Layer:    Layer{State: govee.State{On: true, Brightness: 100, Color: &pink, Segments: segs}},
		Boundary: end, Ending: &red,
	}}
	if got := Resolve(end.Add(-2*time.Minute), in).Layer.State.Segments[0].Color; got != pink {
		t.Fatalf("two minutes left stays pink: %+v", got)
	}
	st := Resolve(end.Add(-59*time.Second), in).Layer.State
	if st.Segments[0].Color != red || *st.Color != red || st.Segments[1].Color != blue {
		t.Fatalf("lit part red, tinted part kept: %+v", st)
	}
	if next, _ := NextChange(end.Add(-2*time.Minute), in); !next.Equal(end.Add(-EndingWarn)) {
		t.Fatalf("wake exactly when the last minute starts: %v", next)
	}
}

func TestPomodoroPulsesOnlyTheLitPart(t *testing.T) {
	pink := color.RGB{R: 255, G: 79, B: 163}
	segs := make([]govee.Segment, 10)
	for i := range segs {
		segs[i] = govee.Segment{Index: i, Color: pink, Brightness: 20}
		if i < 5 {
			segs[i].Brightness = 100
		}
	}
	in := Inputs{Caps: stripCaps(10), Pomo: &Pomo{
		Layer:    Layer{State: govee.State{On: true, Brightness: 100, Color: &pink, Segments: segs}, Effect: effect.Pulse},
		Boundary: step(0).Add(time.Hour),
	}}
	r := Resolve(step(1), in) // the dim half of a pulse
	if got := segBri(r.Layer.State); !eq(got, []int{50, 50, 50, 50, 50, 20, 20, 20, 20, 20}) {
		t.Fatalf("%v", got)
	}
	if segs[0].Brightness != 100 {
		t.Fatal("the input layer must not be modified")
	}
	if got := segBri(Resolve(step(0), in).Layer.State); got[0] != 100 || got[5] != 20 {
		t.Fatalf("%v", got)
	}
	// A paused timer holds still.
	in.Pomo.Boundary = time.Time{}
	if got := segBri(Resolve(step(1), in).Layer.State); got[0] != 100 {
		t.Fatalf("%v", got)
	}
}
