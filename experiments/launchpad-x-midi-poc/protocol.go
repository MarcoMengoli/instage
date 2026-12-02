package main

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

var header = []byte{0xf0, 0, 0x20, 0x29, 2, 0x0c}
var inquiry = []byte{0xf0, 0x7e, 0x7f, 6, 1, 0xf7}

func sysex(command byte, payload ...byte) []byte {
	msg := append(bytes.Clone(header), command)
	msg = append(msg, payload...)
	return append(msg, 0xf7)
}

// Decimal Programmer addresses follow the physical diagram (99 is the logo).
func surface(id int) bool { return id >= 11 && id <= 99 && id%10 >= 1 }
func grid(id int) bool    { return surface(id) && id < 90 && id%10 <= 8 }

var ids = func() []int {
	var list []int
	for row := 9; row >= 1; row-- {
		for col := 1; col <= 9; col++ {
			list = append(list, row*10+col)
		}
	}
	return list
}()

type LED struct {
	Kind int // 0 palette, 1 flash, 2 pulse, 3 RGB
	A, B int
	RGB  [3]int
}

func (l LED) valid() bool {
	if l.Kind < 0 || l.Kind > 3 {
		return false
	}
	for _, v := range []int{l.A, l.B, l.RGB[0], l.RGB[1], l.RGB[2]} {
		if v < 0 || v > 127 {
			return false
		}
	}
	return true
}
func (l LED) spec(id int) []byte {
	b := []byte{byte(l.Kind), byte(id)}
	switch l.Kind {
	case 1:
		return append(b, byte(l.B), byte(l.A))
	case 3:
		return append(b, byte(l.RGB[0]), byte(l.RGB[1]), byte(l.RGB[2]))
	default:
		return append(b, byte(l.A))
	}
}

type frame [100]LED

func (f frame) batch(targets []int) []byte {
	var data []byte
	for _, id := range targets {
		data = append(data, f[id].spec(id)...)
	}
	return sysex(3, data...)
}
func (l LED) individual(id int) [][]byte {
	status := byte(0x90)
	if !grid(id) {
		status = 0xb0
	}
	switch l.Kind {
	case 1:
		return [][]byte{{status, byte(id), byte(l.A)}, {status + 1, byte(id), byte(l.B)}}
	case 3:
		return [][]byte{sysex(3, l.spec(id)...)}
	default:
		return [][]byte{{status + byte(l.Kind), byte(id), byte(l.A)}}
	}
}

func decode(b []byte) string {
	if len(b) == 0 {
		return "empty"
	}
	ch := int(b[0]&15) + 1
	if len(b) == 3 {
		label := map[byte]string{8: "Note Off (release velocity)", 9: "Note On (velocity)", 10: "Poly pressure", 11: "CC", 14: "Pitch bend"}[b[0]>>4]
		if b[0]>>4 == 9 && b[2] == 0 {
			label = "Note On (velocity 0 / release)"
		}
		if label != "" {
			return fmt.Sprintf("%s ch%d #%d = %d", label, ch, b[1], b[2])
		}
	}
	if len(b) == 2 && b[0]>>4 == 13 {
		return fmt.Sprintf("Channel pressure ch%d = %d", ch, b[1])
	}
	if len(b) == 2 && b[0]>>4 == 12 {
		return fmt.Sprintf("Program change ch%d = %d", ch, b[1])
	}
	if bytes.HasPrefix(b, header) && len(b) >= 8 {
		if b[6] == 10 && len(b) == 10 {
			return fmt.Sprintf("LED feedback internal=%d external=%d", b[7], b[8])
		}
		if b[6] == 14 && len(b) == 9 {
			return fmt.Sprintf("LPX mode %d (0 Live, 1 Programmer)", b[7])
		}
		return fmt.Sprintf("LPX SysEx %02Xh", b[6])
	}
	if b[0] == 0xf0 {
		return "SysEx"
	}
	if b[0] == 0xf8 {
		return "MIDI clock"
	}
	return fmt.Sprintf("MIDI %02Xh", b[0])
}

func parseManual(s string) ([]byte, error) {
	var b []byte
	for _, part := range strings.Fields(s) {
		v, err := hex.DecodeString(part)
		if err != nil || len(v) != 1 {
			return nil, errors.New("use two hex digits per byte, separated by spaces")
		}
		b = append(b, v[0])
	}
	if len(b) == 3 && b[1] < 128 && b[2] < 128 {
		switch b[0] >> 4 {
		case 8, 9, 11:
			return b, nil
		}
	}
	if bytes.Equal(b, inquiry) {
		return b, nil
	}
	if len(b) >= 8 && bytes.HasPrefix(b, header) && b[len(b)-1] == 0xf7 {
		if len(b) == 8 && (b[6] == 0x0a || b[6] == 0x0e) {
			return b, nil
		}
		if b[6] == 3 {
			if _, err := readLEDs(b[7 : len(b)-1]); err == nil {
				return b, nil
			}
		}
	}
	return nil, errors.New("allowed: Note On/Off, CC, identity inquiry, LPX mode/feedback queries and LED lighting")
}

func readLEDs(data []byte) (map[int]LED, error) {
	result := make(map[int]LED)
	for n := 0; len(data) > 0 && n < 81; n++ {
		if len(data) < 3 || data[0] > 3 || !surface(int(data[1])) {
			break
		}
		size := []int{3, 4, 3, 5}[data[0]]
		if len(data) < size {
			break
		}
		id := int(data[1])
		l := LED{Kind: int(data[0]), A: int(data[2])}
		switch l.Kind {
		case 1:
			l.B, l.A = int(data[2]), int(data[3])
		case 3:
			l.A = 0
			l.RGB = [3]int{int(data[2]), int(data[3]), int(data[4])}
		}
		if !l.valid() {
			break
		}
		result[id] = l
		data = data[size:]
	}
	if len(data) > 0 || len(result) == 0 {
		return nil, errors.New("invalid LED specification")
	}
	return result, nil
}
