package tui

import (
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/adnair2024/beacon/internal/color"
	"github.com/adnair2024/beacon/internal/govee"
	"github.com/adnair2024/beacon/internal/state"
)

// Opening and quitting the TUI play a chase on the light: the whole strip
// white with one red segment that steps from segment 0 to the last. The frames
// are manual overrides written to the state file, so whoever drives the light
// (a daemon, or this TUI's own engine) applies them like any other override,
// rate limits and change-only sending included. Two segments change per frame.
const (
	animStep = 900 * time.Millisecond // two requests a frame stays under the cloud limit
	// animFrameTTL keeps a crashed TUI from leaving a frame on the light.
	animFrameTTL = 30 * time.Second
	// animSettle is how long a quitting engine-mode TUI waits for its own engine
	// to apply the final state before it stops that engine.
	animSettle = 10 * time.Second
)

var (
	animWhite = color.RGB{R: 255, G: 255, B: 255}
	animRed   = color.RGB{R: 255}
)

type animKind int

const (
	animOpen     animKind = iota // restore what was in force when the chase ends
	animClose                    // chase, restore, quit
	animCloseOff                 // chase, lights off, quit
)

type animState struct {
	kind animKind
	i    int // next frame to write
	prev *state.Override
}

type (
	animTickMsg  struct{}
	animStartMsg struct{ prev *state.Override }
	animDoneMsg  struct {
		kind animKind
		err  error
	}
)

func animTick(d time.Duration) tea.Cmd {
	return tea.Tick(d, func(time.Time) tea.Msg { return animTickMsg{} })
}

// canAnimate needs somebody to apply the frames and a strip with segments.
func (a *app) canAnimate() bool {
	c := a.caps()
	return a.cfg.TUI.Animations && a.o.Mode != ModeOffline && c.Segments && c.SegmentCount >= 2
}

// animFrame is the whole strip white with segment i red. The whole-strip color
// paints every segment white, so a frame only names the segments that differ
// from the frame before: the one turning white and the one turning red. That
// keeps each frame to one or two requests; naming all of them would cost a
// dozen on the first frame, longer than an apply is allowed to take, and the
// frames behind it would never be seen.
func animFrame(caps govee.Capabilities, i int) govee.State {
	white := animWhite
	var segs []govee.Segment
	if i > 0 {
		segs = append(segs, govee.Segment{Index: i - 1, Color: animWhite})
	}
	red := govee.Segment{Index: i, Color: animRed}
	if i == 0 && caps.SegBrightness {
		red.Brightness = 100 // Claude's breathing may have left segment 0 dim
	}
	segs = append(segs, red)
	return govee.State{On: true, Color: &white, Brightness: 100, Segments: segs}
}

// isLightsOff is the override the "quit and turn off" key leaves behind. Opening
// the TUI clears it, which is what turns the lights back on.
func isLightsOff(o *state.Override) bool {
	return o != nil && !o.State.On && o.State.Color == nil && o.State.Kelvin == 0 && len(o.State.Segments) == 0
}

// startAnim begins the chase (or, with skip, goes straight to its ending).
func (a *app) startAnim(kind animKind, skip bool) tea.Cmd {
	a.anim = &animState{kind: kind}
	if skip {
		a.anim.i = a.caps().SegmentCount
	}
	if kind == animOpen {
		a.setStatus("starting up…", false)
	} else {
		a.setStatus("closing…", false)
	}
	store := a.o.Store
	return func() tea.Msg {
		f, _ := store.Load()
		return animStartMsg{prev: f.Override}
	}
}

func (a *app) onAnimStart(m animStartMsg) tea.Cmd {
	if a.anim == nil {
		return nil
	}
	a.anim.prev = m.prev
	return animTick(0)
}

func (a *app) onAnimTick() tea.Cmd {
	if a.anim == nil {
		return nil
	}
	caps := a.caps()
	if a.anim.i < caps.SegmentCount {
		i := a.anim.i
		a.anim.i++
		return tea.Batch(a.writeFrame(animFrame(caps, i)), animTick(animStep))
	}
	return a.finishAnim()
}

func (a *app) writeFrame(st govee.State) tea.Cmd {
	store := a.o.Store
	return func() tea.Msg {
		_ = store.Update(func(f *state.File) error {
			f.Override = &state.Override{State: st, ExpiresAt: time.Now().Add(animFrameTTL)}
			return nil
		})
		return nil
	}
}

// restore puts back the override that was in force before the chase. The
// lights-off override from a previous "quit and turn off" is dropped instead,
// so reopening the TUI brings the lights back.
func restore(store *state.Store, prev *state.Override) error {
	return store.Update(func(f *state.File) error {
		if prev == nil || isLightsOff(prev) {
			f.Override = nil
		} else {
			f.Override = prev
		}
		return nil
	})
}

func (a *app) finishAnim() tea.Cmd {
	kind, prev, store := a.anim.kind, a.anim.prev, a.o.Store
	waitForEngine := a.o.Mode == ModeEngine
	return func() tea.Msg {
		var err error
		if kind == animCloseOff {
			err = store.Update(func(f *state.File) error {
				f.Override = &state.Override{State: govee.State{}} // until cleared
				return nil
			})
		} else {
			err = restore(store, prev)
		}
		if kind != animOpen && waitForEngine {
			// This TUI is the engine: it stops when the TUI quits, so let it
			// apply the final state first.
			settle(store, kind == animCloseOff)
		}
		return animDoneMsg{kind: kind, err: err}
	}
}

// settle waits until the light has moved on from the last chase frame (or, for
// lights off, until it is off), up to animSettle.
func settle(store *state.Store, off bool) {
	deadline := time.Now().Add(animSettle)
	for time.Now().Before(deadline) {
		time.Sleep(300 * time.Millisecond)
		f, err := store.Load()
		if err != nil || f.LastApplied == nil {
			continue
		}
		la := f.LastApplied
		switch {
		case off && !la.On:
			return
		case !off && !isChaseFrame(la):
			return
		}
	}
}

// isChaseFrame reports whether st looks like one of the chase's frames.
func isChaseFrame(st *govee.State) bool {
	if st.Color == nil || *st.Color != animWhite {
		return false
	}
	for _, s := range st.Segments {
		if s.Color != animWhite && s.Color != animRed {
			return false
		}
	}
	return len(st.Segments) > 0
}

func (a *app) onAnimDone(m animDoneMsg) tea.Cmd {
	a.anim = nil
	if m.err != nil {
		a.setStatus("light: "+m.err.Error(), true)
	} else {
		a.setStatus("", false)
	}
	if m.kind == animOpen {
		return a.snapCmd()
	}
	return tea.Quit
}

// abortAnim cuts the chase short (ctrl+c): put things back, then quit.
func (a *app) abortAnim() tea.Cmd {
	prev, store := a.anim.prev, a.o.Store
	a.anim = nil
	return func() tea.Msg {
		_ = restore(store, prev)
		return tea.Quit()
	}
}

// quit leaves the TUI, playing the chase first when animations are on. With
// off, the lights are turned off at the end and stay off until the next open.
func (a *app) quit(off bool) tea.Cmd {
	if a.anim != nil {
		return nil
	}
	if a.o.Mode == ModeOffline || a.o.Store == nil {
		return tea.Quit
	}
	if a.canAnimate() {
		if off {
			return a.startAnim(animCloseOff, false)
		}
		return a.startAnim(animClose, false)
	}
	if off { // no chase to play, but the lights should still go off
		return a.startAnim(animCloseOff, true)
	}
	return tea.Quit
}
