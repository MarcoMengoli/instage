package main

import (
	"fmt"
	"time"
)

var colors = [8][3]int{{127, 0, 0}, {127, 40, 0}, {115, 100, 0}, {0, 127, 0}, {0, 100, 105}, {0, 0, 127}, {87, 0, 100}, {100, 100, 100}}
var speeds = [8]float64{0.125, 0.25, 0.5, 1, 2, 4, 8, 16}
var speedNames = [8]string{"⅛", "¼", "½", "1", "2", "4", "8", "16"}

type simulation struct {
	Enabled, Auto                bool
	Palette, Group, Scene, Speed int
	BPM                          float64
	Lamps                        [8]int // 0 off, 1..8 palette
	held                         [8]bool
	toggled                      [8]bool
	lastTap                      time.Time
	intervals                    []time.Duration
	beatStart                    time.Time
}

func (s *simulation) off() {
	s.Lamps = [8]int{}
	s.held, s.toggled = [8]bool{}, [8]bool{}
	s.Scene = 0
}
func (s *simulation) releaseHolds() {
	for i, on := range s.held {
		if on {
			s.Lamps[i] = 0
			s.held[i] = false
		}
	}
}
func (s *simulation) tap(now time.Time) {
	d := now.Sub(s.lastTap)
	if s.lastTap.IsZero() || d > 3*time.Second {
		s.intervals = nil
	} else if d >= 150*time.Millisecond {
		s.intervals = append(s.intervals, d)
		if len(s.intervals) > 4 {
			s.intervals = s.intervals[1:]
		}
		var total time.Duration
		for _, v := range s.intervals {
			total += v
		}
		s.BPM = float64(time.Minute) * float64(len(s.intervals)) / float64(total)
	} else {
		return
	}
	s.lastTap, s.beatStart = now, now
}
func (s *simulation) beat(now time.Time) bool {
	period := time.Duration(float64(time.Minute) / s.BPM)
	return now.Sub(s.beatStart)%period < period/4
}
func (s *simulation) pad(id int, down bool, now time.Time) {
	if !s.Enabled {
		return
	}
	i := id%10 - 1
	if grid(id) && id/10 == 6 {
		if down {
			s.Auto = false
			s.toggled[i] = false
			s.Lamps[i] = s.Palette + 1
		} else if s.held[i] {
			s.Lamps[i] = 0
		}
		s.held[i] = down
		return
	}
	if !down {
		return
	}
	switch id {
	case 91:
		s.Auto = false
		return
	case 92:
		s.Auto = true
		s.off()
		return
	case 93:
		s.off()
		return
	case 94:
		s.tap(now)
		return
	}
	if !grid(id) {
		return
	}
	switch id / 10 {
	case 8:
		s.Palette = i
		if s.Lamps[s.Group] != 0 {
			s.Lamps[s.Group] = i + 1
		}
	case 7:
		s.Group = i
	case 5:
		if !s.held[i] {
			s.Auto = false
			s.toggled[i] = !s.toggled[i]
			s.Lamps[i] = 0
			if s.toggled[i] {
				s.Lamps[i] = s.Palette + 1
			}
		}
	case 4, 3, 2:
		s.Scene = id
		for j := range s.Lamps {
			if s.held[j] {
				continue
			}
			s.toggled[j] = false
			s.Lamps[j] = 0
			if (j+i)%int(6-id/10) == 0 {
				s.Lamps[j] = (j+i+id/10)%8 + 1
			}
		}
	case 1:
		s.Speed = i
	}
}

func label(id int) string {
	if grid(id) {
		n := id % 10
		if id/10 == 1 {
			return "×" + speedNames[n-1]
		}
		role := map[int]string{8: "Color", 7: "Group", 6: "Hold", 5: "Toggle", 4: "Scene", 3: "Scene", 2: "Scene"}[id/10]
		if id/10 >= 2 && id/10 <= 4 {
			n = (4-id/10)*8 + n
		}
		return fmt.Sprintf("%s %d", role, n)
	}
	return map[int]string{91: "Manual", 92: "Auto", 93: "All off", 94: "Tap", 99: "Logo"}[id]
}
func rgb(i int, divisor int) LED {
	l := LED{Kind: 3, RGB: colors[i]}
	for k := range l.RGB {
		l.RGB[k] /= divisor
	}
	return l
}
func (s *simulation) render(now time.Time) frame {
	var f frame
	for i := 0; i < 8; i++ {
		f[81+i] = rgb(i, 4)
		f[71+i] = LED{A: 1}
		f[61+i] = LED{A: 1}
		f[51+i] = LED{A: 1}
		if s.Lamps[i] != 0 {
			color := rgb(s.Lamps[i]-1, 1)
			f[71+i] = color
			if s.held[i] {
				f[61+i] = color
			}
			if s.toggled[i] {
				f[51+i] = color
			}
		}
		for _, base := range []int{21, 31, 41} {
			f[base+i] = LED{A: 1}
		}
		f[11+i] = LED{A: 1}
	}
	f[81+s.Palette] = rgb(s.Palette, 1)
	f[71+s.Group] = LED{Kind: 2, A: 3}
	f[11+s.Speed] = LED{A: 21}
	if s.Scene != 0 {
		f[s.Scene] = LED{Kind: 2, A: 21}
	}
	f[91], f[92] = LED{A: 21}, LED{A: 1}
	if s.Auto {
		f[91], f[92] = f[92], f[91]
	}
	f[93] = LED{A: 5}
	if s.beat(now) {
		f[94] = LED{A: 3}
	}
	return f
}
