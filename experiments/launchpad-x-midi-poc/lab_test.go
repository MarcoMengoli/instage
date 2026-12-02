package main

import (
	"bytes"
	"slices"
	"testing"
	"time"

	rt "gitlab.com/gomidi/midi/v2/drivers/rtmididrv/imported/rtmidi"
)

func TestProgrammerSurfaceAndEncoding(t *testing.T) {
	var f frame
	f[11], f[12], f[13] = LED{A: 13}, LED{Kind: 1, B: 21, A: 23}, LED{Kind: 2, A: 37}
	// Novation's three-pad example, followed by custom RGB on the logo.
	f[99] = LED{Kind: 3, RGB: [3]int{127, 0, 65}}
	want := []byte{0xf0, 0, 0x20, 0x29, 2, 12, 3, 0, 11, 13, 1, 12, 21, 23, 2, 13, 37, 3, 99, 127, 0, 65, 0xf7}
	if got := f.batch([]int{11, 12, 13, 99}); !bytes.Equal(got, want) {
		t.Fatalf("LED batch: % X", got)
	}
	for _, test := range []struct {
		id   int
		led  LED
		want [][]byte
	}{
		{11, LED{A: 5}, [][]byte{{0x90, 11, 5}}},
		{91, LED{Kind: 1, A: 4, B: 5}, [][]byte{{0xb0, 91, 4}, {0xb1, 91, 5}}},
		{18, LED{Kind: 2, A: 45}, [][]byte{{0x92, 18, 45}}},
	} {
		got := test.led.individual(test.id)
		if !slices.EqualFunc(got, test.want, bytes.Equal) {
			t.Fatalf("individual %d: % X", test.id, got)
		}
	}
	entries, err := readLEDs(f.batch(ids)[7 : len(f.batch(ids))-1])
	if err != nil || len(entries) != 81 || ids[0] != 91 || ids[72] != 11 {
		t.Fatalf("physical surface: %d entries, %v", len(entries), err)
	}
	for _, s := range []string{"F0 00 20 29 02 0C 0A 00 01 F7", "F0 00 20 29 02 0C 03 03 0B FF 00 00 F7", "90 0B", "B0 80 01", "F0 7D 01 F7"} {
		if _, err := parseManual(s); err == nil {
			t.Errorf("accepted invalid or configuration write %q", s)
		}
	}
}

type recorder struct {
	rt.MIDIOut
	sent [][]byte
}

func (r *recorder) SendMessage(b []byte) error { r.sent = append(r.sent, bytes.Clone(b)); return nil }
func (r *recorder) Close() error               { return nil }

type inputStub struct{ rt.MIDIIn }

func (inputStub) Close() error { return nil }

func TestHoldOverridesToggleAcrossInputSources(t *testing.T) {
	now := time.Now()
	l := newLab(now)
	out := &recorder{}
	l.out = out
	l.in = inputStub{}
	l.mode = 1
	l.sim.Enabled = true
	for _, b := range [][]byte{{0x90, 51, 100}, {0x90, 51, 80}, {0xa0, 51, 0}, {0xd0, 60}, {0x90, 51, 0}} {
		if err := l.receive(b, now); err != nil {
			t.Fatal(err)
		}
	}
	if !l.sim.toggled[0] || l.sim.Lamps[0] != 1 {
		t.Fatal("repeat/pressure/release changed Toggle")
	}
	l.receive([]byte{0x90, 61, 100}, now)
	l.act(action{Op: "press", ID: 62}, now)
	l.receive([]byte{0x90, 51, 127}, now)
	if l.sim.toggled[0] || l.sim.Lamps[0] != 1 || l.sim.Lamps[1] != 1 {
		t.Fatal("independent Hold or precedence failed")
	}
	l.receive([]byte{0x80, 61, 64}, now)
	if l.sim.Lamps[0] != 0 || l.sim.Lamps[1] != 1 {
		t.Fatal("release restored Toggle or cleared another lamp")
	}
	if len(out.sent) == 0 {
		t.Fatal("no LED feedback")
	}
	for _, b := range out.sent {
		if !bytes.HasPrefix(b, sysex(3)[:7]) {
			t.Fatalf("input echoed: % X", b)
		}
	}
	if err := l.disconnect(true); err != nil {
		t.Fatal(err)
	}
	if l.sim.Lamps[1] != 0 || l.pressed[62] != 0 {
		t.Fatal("disconnect retained Hold")
	}
}

func TestModeRestoreAndReconnectFeedback(t *testing.T) {
	for _, previous := range []int{-1, 0, 1} {
		l := newLab(time.Now())
		out := &recorder{}
		l.in = inputStub{}
		l.out = out
		l.leds[88] = LED{A: 5}
		if previous >= 0 {
			if err := l.receive(sysex(14, byte(previous)), time.Now()); err != nil {
				t.Fatal(err)
			}
		}
		if err := l.setMode(1); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(out.sent[len(out.sent)-1], l.leds.batch(ids)) {
			t.Fatal("missing LED resync")
		}
		if err := l.disconnect(true); err != nil {
			t.Fatal(err)
		}
		if got := out.sent[len(out.sent)-1]; !bytes.Equal(got, sysex(14, byte(max(previous, 0)))) {
			t.Fatalf("restore from %d: % X", previous, got)
		}
	}
}
func TestTapPauseSpeedAndAuto(t *testing.T) {
	now := time.Now()
	l := newLab(now)
	l.sim.Enabled = true
	for _, d := range []time.Duration{0, 450 * time.Millisecond, time.Second} {
		l.sim.pad(94, true, now.Add(d))
	}
	if l.sim.BPM != 120 {
		t.Fatalf("irregular tap average = %g", l.sim.BPM)
	}
	l.sim.pad(94, true, now.Add(6*time.Second))
	l.sim.pad(94, true, now.Add(7*time.Second))
	if l.sim.BPM != 60 {
		t.Fatalf("new phrase BPM = %g", l.sim.BPM)
	}
	l.sim.pad(18, true, now)
	l.sim.pad(41, true, now)
	if speeds[l.sim.Speed] != 16 || l.sim.Scene != 41 || l.sim.Lamps == [8]int{} {
		t.Fatal("scene or speed missing")
	}
	l.sim.pad(92, true, now)
	if !l.sim.Auto || l.sim.Scene != 0 || l.sim.Lamps != [8]int{} {
		t.Fatal("Auto did not clear overrides")
	}
}
