// Package sample holds a short recording of a voicemail greeting, to check the connector end to end.
package sample

import (
	_ "embed"
	"encoding/binary"
	"errors"
)

//go:embed machine.wav
var Machine []byte

// PCM returns the samples of an 8 kHz, 16-bit, mono WAV file.
func PCM(wav []byte) ([]byte, error) {
	if len(wav) < 12 || string(wav[:4]) != "RIFF" || string(wav[8:12]) != "WAVE" {
		return nil, errors.New("not a WAV file")
	}
	var fmtOK bool
	for p := 12; p+8 <= len(wav); {
		id, size := string(wav[p:p+4]), int(binary.LittleEndian.Uint32(wav[p+4:p+8]))
		body := wav[p+8 : min(p+8+size, len(wav))]
		switch id {
		case "fmt ":
			if len(body) < 16 {
				return nil, errors.New("short fmt chunk")
			}
			format, channels := binary.LittleEndian.Uint16(body[0:2]), binary.LittleEndian.Uint16(body[2:4])
			rate, bits := binary.LittleEndian.Uint32(body[4:8]), binary.LittleEndian.Uint16(body[14:16])
			if format != 1 || channels != 1 || rate != 8000 || bits != 16 {
				return nil, errors.New("the WAV must be 8 kHz, 16-bit, mono linear PCM")
			}
			fmtOK = true
		case "data":
			if !fmtOK {
				return nil, errors.New("WAV data before its format")
			}
			return body, nil
		}
		p += 8 + size + size%2
	}
	return nil, errors.New("no audio in the WAV file")
}
