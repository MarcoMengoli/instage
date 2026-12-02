package main

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	rt "gitlab.com/gomidi/midi/v2/drivers/rtmididrv/imported/rtmidi"
)

type port struct {
	Index int
	Name  string
}
type ports struct{ In, Out []port }

func names(d rt.MIDI) ([]port, error) {
	count, err := d.PortCount()
	if err != nil {
		return nil, err
	}
	list := make([]port, 0, count)
	for i := 0; i < count; i++ {
		name, err := d.PortName(i)
		if err != nil {
			return nil, err
		}
		list = append(list, port{i, name})
	}
	return list, nil
}
func scan() (ports, error) {
	var p ports
	in, err := rt.NewMIDIInDefault()
	if err != nil {
		return p, err
	}
	defer in.Close()
	out, err := rt.NewMIDIOutDefault()
	if err != nil {
		return p, err
	}
	defer out.Close()
	p.In, err = names(in)
	if err == nil {
		p.Out, err = names(out)
	}
	return p, err
}

type event struct {
	Seq            uint64
	At             time.Time
	Dir, Hex, Text string
}
type lab struct {
	mu                                          sync.Mutex
	in                                          rt.MIDIIn
	out                                         rt.MIDIOut
	input, output                               port
	mode, previous                              int // -1 unknown
	touched, resubmit, clock                    bool
	sim                                         simulation
	leds                                        frame
	pressed                                     [100]byte // bit 0 MIDI, bit 1 browser
	pattern                                     string
	step                                        int
	ink                                         LED
	nextStep, nextClock, checkAt, queryDeadline time.Time
	events                                      [160]event
	seq, clearAt, errors                        uint64
	rx, tx, rxBase, txBase, rxRate, txRate      uint64
	rateAt                                      time.Time
	lastWrite                                   time.Duration
	fault                                       string
}

func newLab(now time.Time) *lab {
	return &lab{mode: -1, previous: -1, sim: simulation{Speed: 3, BPM: 120, beatStart: now}, rateAt: now}
}

func (l *lab) log(now time.Time, dir string, b []byte, detail string) {
	if dir == "ERR" {
		l.errors++
	}
	l.seq++
	raw := fmt.Sprintf("% X", b[:min(len(b), 512)])
	if len(b) > 512 {
		raw += " …"
	}
	l.events[(l.seq-1)%uint64(len(l.events))] = event{l.seq, now, dir, raw, detail}
}
func (l *lab) send(b []byte) error {
	if l.out == nil {
		return errors.New("select and connect both MIDI ports first")
	}
	start := time.Now()
	err := l.out.SendMessage(b)
	l.lastWrite = time.Since(start)
	if err != nil {
		l.fault = err.Error()
		l.log(start, "ERR", b, l.fault)
		return err
	}
	l.tx++
	l.log(start, "OUT", b, decode(b))
	return nil
}
func (l *lab) connect(input, output port) (err error) {
	if l.in != nil {
		return errors.New("disconnect before changing ports")
	}
	if input.Name == "" || output.Name == "" {
		return errors.New("select both LPX MIDI ports")
	}
	for _, p := range []port{input, output} {
		if strings.Contains(strings.ToUpper(p.Name), "DAW") {
			return errors.New("select LPX MIDI, not LPX DAW")
		}
	}
	in, err := rt.NewMIDIIn(rt.APIUnspecified, "InStage LPX input", 1024)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			in.Close()
		}
	}()
	out, err := rt.NewMIDIOutDefault()
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			out.Close()
		}
	}()
	for _, v := range []struct {
		d rt.MIDI
		p port
	}{{in, input}, {out, output}} {
		list, err := names(v.d)
		if err != nil {
			return err
		}
		if !slices.Contains(list, v.p) {
			return errors.New("ports changed; refresh and select again")
		}
		if err := v.d.OpenPort(v.p.Index, "LPX lab"); err != nil {
			return err
		}
	}
	if err = in.IgnoreTypes(false, false, false); err != nil {
		return err
	}
	l.in, l.out, l.input, l.output = in, out, input, output
	l.fault = ""
	l.mode, l.previous = -1, -1
	l.queryDeadline = time.Now().Add(400 * time.Millisecond)
	l.checkAt = time.Now().Add(time.Second)
	err = l.send(sysex(0x0e))
	if err != nil {
		l.in, l.out = nil, nil
	}
	return err
}
func (l *lab) release() {
	l.pressed = [100]byte{}
	l.sim.releaseHolds()
	if l.sim.Enabled {
		l.leds = l.sim.render(time.Now())
	}
}
func (l *lab) disconnect(restore bool) error {
	var err error
	if l.out != nil {
		if restore && l.touched {
			err = l.send(sysex(14, byte(max(l.previous, 0))))
		}
		err = errors.Join(err, l.in.Close(), l.out.Close())
	}
	l.in, l.out = nil, nil
	l.mode, l.previous = -1, -1
	l.touched, l.clock = false, false
	l.pattern = ""
	l.release()
	return err
}
func (l *lab) setMode(mode int) error {
	if l.previous < 0 && time.Now().Before(l.queryDeadline) && l.in != nil {
		return errors.New("waiting for initial mode readback; retry shortly")
	}
	if err := l.send(sysex(14, byte(mode))); err != nil {
		return err
	}
	l.touched = true
	l.mode = mode
	l.release()
	if mode == 1 {
		return l.send(l.leds.batch(ids))
	}
	l.pattern = ""
	l.clock = false
	return nil
}

// Keep the preview in Go, even when exercising the simulation offline.
func (l *lab) refresh(now time.Time, force int) error {
	if !l.sim.Enabled {
		return nil
	}
	next := l.sim.render(now)
	var changes []int
	for _, id := range ids {
		if next[id] != l.leds[id] || force == id {
			changes = append(changes, id)
		}
	}
	l.leds = next
	if len(changes) > 0 && l.out != nil && l.mode == 1 {
		return l.send(next.batch(changes))
	}
	return nil
}
func (l *lab) press(id int, down bool, source byte, now time.Time) error {
	if !surface(id) || id == 99 {
		return nil
	}
	was := l.pressed[id] != 0
	if down {
		l.pressed[id] |= source
	} else {
		l.pressed[id] &^= source
	}
	if is := l.pressed[id] != 0; was != is {
		l.sim.pad(id, is, now)
	}
	force := 0
	if l.resubmit && source == 1 {
		force = id
	}
	if force != 0 && !l.sim.Enabled && l.mode == 1 {
		return l.send(l.leds.batch([]int{id}))
	}
	return l.refresh(now, force)
}
func (l *lab) receive(b []byte, now time.Time) error {
	l.rx++
	l.log(now, "IN", b, decode(b))
	if len(b) == 9 && bytes.HasPrefix(b, header) && b[6] == 14 && b[7] <= 1 && b[8] == 0xf7 {
		mode := int(b[7])
		if !l.touched && l.previous < 0 {
			l.previous = mode
		}
		if mode != l.mode {
			l.mode = mode
			l.release()
			if mode == 1 {
				return l.send(l.leds.batch(ids))
			}
			l.clock = false
			l.pattern = ""
		}
		return nil
	}
	if len(b) != 3 || b[0]&15 != 0 || l.mode != 1 {
		return nil
	}
	id := int(b[1])
	if !surface(id) {
		return nil
	}
	switch b[0] {
	case 0x80, 0x90:
		if grid(id) {
			return l.press(id, b[0] == 0x90 && b[2] != 0, 1, now)
		}
	case 0xb0:
		if !grid(id) {
			return l.press(id, b[2] != 0, 1, now)
		}
	case 0xa0:
		if l.resubmit && grid(id) {
			return l.send(l.leds.batch([]int{id}))
		}
	}
	return nil
}

// The binding's queued read accepts packets up to 64 KiB. Report and drop
// the session if a non-LPX device presents a larger SysEx.
func readPacket(in rt.MIDIIn) (b []byte, err error) {
	defer func() {
		if v := recover(); v != nil {
			err = fmt.Errorf("RtMidi input: %v", v)
		}
	}()
	b, _, err = in.Message()
	return
}
func (l *lab) tick(now time.Time) error {
	if elapsed := now.Sub(l.rateAt); elapsed >= time.Second {
		l.rxRate = uint64(float64(l.rx-l.rxBase)/elapsed.Seconds() + 0.5)
		l.txRate = uint64(float64(l.tx-l.txBase)/elapsed.Seconds() + 0.5)
		l.rxBase, l.txBase, l.rateAt = l.rx, l.tx, now
	}
	if l.in == nil {
		return l.refresh(now, 0)
	}
	if !now.Before(l.checkAt) {
		for _, v := range []struct {
			d rt.MIDI
			p port
		}{{l.in, l.input}, {l.out, l.output}} {
			list, err := names(v.d)
			if err != nil {
				return err
			}
			if !slices.ContainsFunc(list, func(p port) bool { return p.Name == v.p.Name }) {
				return fmt.Errorf("USB port removed: %s", v.p.Name)
			}
		}
		l.checkAt = now.Add(time.Second)
	}
	for i := 0; i < 64; i++ {
		b, err := readPacket(l.in)
		if err != nil {
			return err
		}
		if len(b) == 0 {
			break
		}
		if err = l.receive(b, time.Now()); err != nil {
			return err
		}
	}
	if l.mode != 1 {
		return l.refresh(now, 0)
	}
	if l.clock && !now.Before(l.nextClock) {
		if err := l.send([]byte{0xf8}); err != nil {
			return err
		}
		interval := time.Duration(float64(time.Minute) / (24 * l.sim.BPM))
		l.nextClock = l.nextClock.Add(interval)
		if !l.nextClock.After(now) {
			l.nextClock = now.Add(interval)
		}
	}
	if l.pattern != "" && !now.Before(l.nextStep) {
		id := 81 - (l.step/8)*10 + l.step%8
		var changed []int
		if l.pattern == "chase" {
			previous := (l.step + 63) % 64
			prevID := 81 - (previous/8)*10 + previous%8
			l.leds[prevID] = LED{}
			changed = append(changed, prevID)
		}
		l.leds[id] = l.ink
		changed = append(changed, id)
		if err := l.send(l.leds.batch(changed)); err != nil {
			return err
		}
		l.step = (l.step + 1) % 64
		if l.pattern == "sweep" && l.step == 0 {
			l.pattern = ""
		}
		l.nextStep = now.Add(time.Duration(float64(time.Minute) / (l.sim.BPM * 4 * speeds[l.sim.Speed])))
	}
	return l.refresh(now, 0)
}
