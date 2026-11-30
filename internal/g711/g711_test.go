package g711

import (
	"encoding/binary"
	"testing"
)

func TestUlawRoundTripIsClose(t *testing.T) {
	for s := -32768; s <= 32767; s += 7 {
		pcm := binary.LittleEndian.AppendUint16(nil, uint16(int16(s)))
		got := int(Decode(Ulaw(nil, pcm)[0]))
		want := max(min(s, clip), -clip)
		tolerance := 4 + abs(want)/16
		if abs(got-want) > tolerance {
			t.Fatalf("sample %d decoded as %d", s, got)
		}
	}
}

func TestKnownCodes(t *testing.T) {
	cases := map[int16]byte{0: 0xff, -1: 0x7f, 32767: 0x80, -32768: 0x00}
	for s, want := range cases {
		if got := encode(s); got != want {
			t.Errorf("encode(%d) = %#x, want %#x", s, got, want)
		}
	}
}

func TestOddTrailingByteIgnored(t *testing.T) {
	if got := Ulaw(nil, []byte{0, 0, 1}); len(got) != 1 {
		t.Fatalf("len = %d", len(got))
	}
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}
