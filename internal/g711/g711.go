// Package g711 encodes 16-bit linear PCM as G.711 µ-law, half the bytes for the same call audio.
package g711

const (
	bias = 0x84
	clip = 32635
)

// Ulaw appends the µ-law encoding of little-endian 16-bit samples in pcm to dst.
// A trailing odd byte is ignored.
func Ulaw(dst, pcm []byte) []byte {
	for i := 0; i+1 < len(pcm); i += 2 {
		dst = append(dst, encode(int16(uint16(pcm[i])|uint16(pcm[i+1])<<8)))
	}
	return dst
}

func encode(s int16) byte {
	sample := int(s)
	sign := 0
	if sample < 0 {
		sign = 0x80
		sample = -sample
	}
	if sample > clip {
		sample = clip
	}
	sample += bias
	exponent := 7
	for mask := 0x4000; sample&mask == 0 && exponent > 0; mask >>= 1 {
		exponent--
	}
	mantissa := (sample >> (exponent + 3)) & 0x0f
	return ^byte(sign | exponent<<4 | mantissa)
}

// Decode returns the linear value of a µ-law byte.
func Decode(u byte) int16 {
	u = ^u
	sign := u & 0x80
	exponent := int(u>>4) & 0x07
	mantissa := int(u & 0x0f)
	sample := ((mantissa << 3) + bias) << exponent
	sample -= bias
	if sign != 0 {
		return int16(-sample)
	}
	return int16(sample)
}
