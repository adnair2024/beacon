package tui

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/adnair2024/beacon/internal/govee"
	"github.com/adnair2024/beacon/internal/govee/fake"
	"github.com/adnair2024/beacon/internal/state"
)

func isQuit(c tea.Cmd) bool {
	if c == nil {
		return false
	}
	_, ok := c().(tea.QuitMsg)
	return ok
}

func TestChaseFrameIsWhiteWithOneRedSegment(t *testing.T) {
	caps := fake.Devices()[0].Caps
	for i := 0; i < caps.SegmentCount; i++ {
		st := animFrame(caps, i)
		if !st.On || st.Color == nil || *st.Color != animWhite {
			t.Fatalf("frame %d: %+v", i, st)
		}
		// Only the segment that turns white and the one that turns red are named;
		// the whole-strip white color covers the rest.
		want := []govee.Segment{{Index: i, Color: animRed}}
		if i > 0 {
			want = []govee.Segment{{Index: i - 1, Color: animWhite}, {Index: i, Color: animRed}}
		} else {
			want[0].Brightness = 100
		}
		if len(st.Segments) != len(want) {
			t.Fatalf("frame %d: %+v", i, st.Segments)
		}
		for j := range want {
			if st.Segments[j] != want[j] {
				t.Fatalf("frame %d segment %d: %+v, want %+v", i, j, st.Segments[j], want[j])
			}
		}
		if !isChaseFrame(&st) {
			t.Fatalf("frame %d should be recognized as a chase frame", i)
		}
	}
}

// drive plays an animation to its end without waiting on the frame timer.
func drive(t *testing.T, ta *testApp, start tea.Cmd) tea.Msg {
	t.Helper()
	ta.Update(start())
	for ta.anim.i < ta.caps().SegmentCount {
		i := ta.anim.i
		ta.onAnimTick()
		if ta.anim.i != i+1 {
			t.Fatalf("frame %d did not advance", i)
		}
		ta.writeFrame(animFrame(ta.caps(), i))() // what the batched command does
		if f, _ := ta.store.Load(); f.Override == nil || !isChaseFrame(&f.Override.State) {
			t.Fatalf("frame %d is not on the override: %+v", i, f.Override)
		}
	}
	return ta.onAnimTick()()
}

func TestQuitAndLightsOffChaseThenLeavesTheLightsOff(t *testing.T) {
	ta := newTestApp(t)
	ta.cfg.TUI.Animations = true
	ta.o.Mode = ModeViewer
	done := drive(t, ta, ta.quit(true))
	d, ok := done.(animDoneMsg)
	if !ok || d.kind != animCloseOff || d.err != nil {
		t.Fatalf("%#v", done)
	}
	if f, _ := ta.store.Load(); !isLightsOff(f.Override) {
		t.Fatalf("lights off override expected: %+v", f.Override)
	}
	if !isQuit(ta.onAnimDone(d)) || ta.anim != nil {
		t.Fatal("finishing the closing chase must quit")
	}
}

func TestPlainQuitChasesThenRestoresWhatWasThere(t *testing.T) {
	ta := newTestApp(t)
	ta.cfg.TUI.Animations = true
	ta.o.Mode = ModeViewer
	pink := govee.State{On: true, Brightness: 40}
	ta.store.Update(func(f *state.File) error { f.Override = &state.Override{State: pink}; return nil })
	done := drive(t, ta, ta.quit(false))
	if d := done.(animDoneMsg); d.kind != animClose {
		t.Fatalf("%#v", done)
	}
	if f, _ := ta.store.Load(); f.Override == nil || f.Override.State.Brightness != 40 {
		t.Fatalf("the earlier override comes back: %+v", f.Override)
	}
}

func TestOpeningBringsTheLightsBackAfterALightsOffQuit(t *testing.T) {
	ta := newTestApp(t)
	ta.cfg.TUI.Animations = true
	ta.o.Mode = ModeViewer
	ta.store.Update(func(f *state.File) error { f.Override = &state.Override{State: govee.State{}}; return nil })
	if !ta.canAnimate() {
		t.Fatal("a viewer with a segmented strip can animate")
	}
	done := drive(t, ta, ta.startAnim(animOpen, false))
	if d := done.(animDoneMsg); d.kind != animOpen {
		t.Fatalf("%#v", done)
	}
	if f, _ := ta.store.Load(); f.Override != nil {
		t.Fatalf("the lights-off override is cleared on open: %+v", f.Override)
	}
	if isQuit(ta.onAnimDone(done.(animDoneMsg))) {
		t.Fatal("opening must not quit")
	}
}

func TestQuitWithoutAnimationsStillHonorsLightsOff(t *testing.T) {
	ta := newTestApp(t)
	ta.o.Mode = ModeViewer // animations are off by default
	if ta.canAnimate() {
		t.Fatal("off by default")
	}
	if !isQuit(ta.quit(false)) {
		t.Fatal("q quits at once")
	}
	done := drive(t, ta, ta.quit(true))
	if d := done.(animDoneMsg); d.kind != animCloseOff {
		t.Fatalf("%#v", done)
	}
	if f, _ := ta.store.Load(); !isLightsOff(f.Override) {
		t.Fatalf("%+v", f.Override)
	}
}

func TestOfflineQuitIsImmediate(t *testing.T) {
	ta := newTestApp(t)
	ta.cfg.TUI.Animations = true
	ta.o.Mode = ModeOffline
	if !isQuit(ta.quit(true)) || !isQuit(ta.quit(false)) {
		t.Fatal("nothing can apply an animation or an off override offline")
	}
}

func TestKeysAreIgnoredWhileTheChasePlaysAndCtrlCRestores(t *testing.T) {
	ta := newTestApp(t)
	ta.cfg.TUI.Animations = true
	ta.o.Mode = ModeViewer
	ta.Update(ta.quit(false)())
	if cmd := ta.handleKey(kmsg("2")); cmd != nil || ta.tab != tabDashboard {
		t.Fatal("the chase owns the keyboard")
	}
	ta.writeFrame(animFrame(ta.caps(), 0))()
	if !isQuit(ta.handleKey(tea.KeyMsg{Type: tea.KeyCtrlC})) {
		t.Fatal("ctrl+c aborts and quits")
	}
	if f, _ := ta.store.Load(); f.Override != nil {
		t.Fatalf("an aborted chase leaves no frame behind: %+v", f.Override)
	}
}
