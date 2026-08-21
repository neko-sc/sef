package sef

// Offset-carrying VLQ (RFC §3.4): 7 value bits per byte, most significant
// group first, high bit = continuation. Multi-byte encodings subtract an
// offset so every value has exactly one representation. Maximum 2³²−1.

const maxVLQ = 1<<32 - 1

func appendVLQ(buf []byte, n uint64) []byte {
	var scratch [5]byte
	i := len(scratch) - 1
	scratch[i] = byte(n & 0x7F)
	n >>= 7
	for n > 0 {
		n--
		i--
		scratch[i] = 0x80 | byte(n&0x7F)
		n >>= 7
	}
	return append(buf, scratch[i:]...)
}

// readVLQ decodes one VLQ from the stream. The accumulator is 64-bit and
// checked against the maximum on every step, so hostile continuation streams
// cannot overflow it (RFC §3.4.2, §11.1).
func (d *decodeState) readVLQ() (uint64, error) {
	var n uint64
	for {
		if d.offset >= len(d.data) {
			return 0, d.errorf("truncated VLQ")
		}
		b := d.data[d.offset]
		d.offset++
		n = n<<7 | uint64(b&0x7F)
		if b&0x80 == 0 {
			if n > maxVLQ {
				return 0, d.errorf("VLQ value %d exceeds maximum 2^32-1", n)
			}
			return n, nil
		}
		n++
		if n > maxVLQ {
			return 0, d.errorf("VLQ value exceeds maximum 2^32-1")
		}
	}
}
