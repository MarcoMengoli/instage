package main

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"
)

//go:embed index.html
var page []byte

type action struct {
	Op             string
	In, Out        port
	ID             int
	LED            LED
	On, Individual bool
	Raw            string
}

func (l *lab) manual(b []byte) error {
	if bytes.Equal(b, inquiry) || (len(b) == 8 && b[0] == 0xf0) {
		return l.send(b)
	}
	if l.mode != 1 || l.sim.Enabled {
		return errors.New("select Programmer and LED bench for manual output")
	}
	if err := l.send(b); err != nil {
		return err
	}
	l.pattern = ""
	if b[0] == 0xf0 {
		colors, _ := readLEDs(b[7 : len(b)-1])
		for id, color := range colors {
			l.leds[id] = color
		}
	} else if id := int(b[1]); surface(id) {
		switch b[0] >> 4 {
		case 8:
			l.leds[id] = LED{}
		case 9, 11:
			switch b[0] & 15 {
			case 0:
				l.leds[id] = LED{A: int(b[2])}
			case 1:
				l.leds[id] = LED{Kind: 1, A: l.leds[id].A, B: int(b[2])}
			case 2:
				l.leds[id] = LED{Kind: 2, A: int(b[2])}
			}
		}
	}
	return nil
}
func (l *lab) act(a action, now time.Time) error {
	switch a.Op {
	case "connect":
		return l.connect(a.In, a.Out)
	case "disconnect":
		return l.disconnect(true)
	case "programmer":
		return l.setMode(1)
	case "live":
		return l.setMode(0)
	case "mode?":
		return l.send(sysex(14))
	case "feedback?":
		return l.send(sysex(10))
	case "clear":
		l.clearAt = l.seq
		return nil
	case "raw":
		b, err := parseManual(a.Raw)
		if err != nil {
			return err
		}
		return l.manual(b)
	case "simulation":
		l.pattern = ""
		l.pressed = [100]byte{}
		l.sim.releaseHolds()
		// Paint released holds before leaving the simulation for the bench.
		if a.On {
			l.sim.Enabled = true
		}
		err := l.refresh(now, 0)
		l.sim.Enabled = a.On
		return err
	case "press", "release":
		if !surface(a.ID) || a.ID == 99 || !l.sim.Enabled {
			return errors.New("choose a simulation control")
		}
		return l.press(a.ID, a.Op == "press", 2, now)
	case "reapply":
		l.resubmit = a.On
		return nil
	case "stop":
		l.pattern = ""
		return nil
	}
	if l.out == nil || l.mode != 1 {
		return errors.New("connect LPX MIDI and enter Programmer first")
	}
	if a.Op == "clock" {
		l.clock = a.On
		l.nextClock = now
		return nil
	}
	if l.sim.Enabled {
		return errors.New("switch to LED bench to edit LEDs")
	}
	if !a.LED.valid() {
		return errors.New("LED type or value outside range 0–127")
	}
	switch a.Op {
	case "pad":
		if !surface(a.ID) {
			return errors.New("invalid LED address")
		}
		l.pattern = ""
		for _, b := range a.LED.individual(a.ID) {
			if err := l.send(b); err != nil {
				return err
			}
		}
		l.leds[a.ID] = a.LED
	case "all", "off", "chase", "sweep":
		l.pattern = ""
		color := a.LED
		if a.Op != "all" {
			color = LED{}
		}
		next := l.leds
		for _, id := range ids {
			next[id] = color
		}
		if a.Individual {
			for _, id := range ids {
				for _, msg := range color.individual(id) {
					if err := l.send(msg); err != nil {
						return err
					}
				}
				l.leds[id] = color
			}
		} else if err := l.send(next.batch(ids)); err != nil {
			return err
		}
		l.leds = next
		if a.Op == "chase" || a.Op == "sweep" {
			l.pattern, l.ink, l.step, l.nextStep = a.Op, a.LED, 0, now
		}
	default:
		return errors.New("unknown action")
	}
	return nil
}

func (l *lab) snapshot(since uint64) any {
	l.mu.Lock()
	defer l.mu.Unlock()
	var events []event
	from := max(min(since, l.seq), l.clearAt)
	if l.seq-from > uint64(len(l.events)) {
		from = l.seq - uint64(len(l.events))
	}
	for n := from; n < l.seq; n++ {
		events = append(events, l.events[n%uint64(len(l.events))])
	}
	return map[string]any{"connected": l.out != nil, "input": l.input, "output": l.output, "mode": l.mode, "previous": l.previous,
		"simulation": l.sim, "leds": l.leds, "pressed": l.pressed, "clock": l.clock, "reapply": l.resubmit, "pattern": l.pattern,
		"events": events, "seq": l.seq, "clearAt": l.clearAt, "fault": l.fault, "rx": l.rxRate, "tx": l.txRate, "writeUs": l.lastWrite.Microseconds(), "errors": l.errors, "speed": speedNames[l.sim.Speed]}
}

func routes(l *lab) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(page)
	})
	mux.HandleFunc("GET /ports", func(w http.ResponseWriter, r *http.Request) {
		l.mu.Lock()
		p, err := scan()
		l.mu.Unlock()
		if err != nil {
			http.Error(w, err.Error(), 503)
			return
		}
		json.NewEncoder(w).Encode(p)
	})
	mux.HandleFunc("GET /layout", func(w http.ResponseWriter, r *http.Request) {
		type cell struct {
			ID    int
			Label string
		}
		var cells []cell
		for _, id := range ids {
			cells = append(cells, cell{id, label(id)})
		}
		json.NewEncoder(w).Encode(cells)
	})
	mux.HandleFunc("GET /state", func(w http.ResponseWriter, r *http.Request) {
		since, _ := strconv.ParseUint(r.URL.Query().Get("since"), 10, 64)
		json.NewEncoder(w).Encode(l.snapshot(since))
	})
	mux.HandleFunc("POST /action", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Content-Type") != "application/json" {
			http.Error(w, "application/json required", 415)
			return
		}
		var a action
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&a); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		l.mu.Lock()
		err := l.act(a, time.Now())
		l.mu.Unlock()
		if err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		w.WriteHeader(204)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "127.0.0.1:8787" && r.Host != "localhost:8787" {
			http.Error(w, "loopback host required", 403)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		mux.ServeHTTP(w, r)
	})
}

func main() {
	listener, err := net.Listen("tcp4", "127.0.0.1:8787")
	if err != nil {
		log.Fatal(err)
	}
	l := newLab(time.Now())
	server := http.Server{Handler: routes(l), ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	fmt.Println("Launchpad X MIDI Lab  http://127.0.0.1:8787  (Ctrl-C to disconnect)")
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case now := <-ticker.C:
			l.mu.Lock()
			if err := l.tick(now); err != nil {
				l.fault = errors.Join(err, l.disconnect(false)).Error()
				l.log(now, "ERR", nil, l.fault)
			}
			l.mu.Unlock()
		case <-ctx.Done():
			shutdown, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			server.Shutdown(shutdown)
			cancel()
			l.mu.Lock()
			err := l.disconnect(true)
			l.mu.Unlock()
			if err != nil {
				log.Print(err)
			}
			return
		case err := <-done:
			log.Print(err)
			l.mu.Lock()
			l.disconnect(true)
			l.mu.Unlock()
			return
		}
	}
}
