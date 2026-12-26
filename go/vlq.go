package sef

// RFC §3.4 subtracts an offset from each higher 7-bit group to give every uint32 one big-endian VLQ encoding.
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

// readVLQByte leaves EOF and longer values to the caller so the single-byte path can inline.
func (d *decodeState) readVLQByte() (uint64, bool) {
	if d.offset < len(d.data) {
		if b := d.data[d.offset]; b < 0x80 {
			d.offset++
			return uint64(b), true
		}
	}
	return 0, false
}

// Check every continuation byte to prevent accumulator overflow (RFC §3.4.2, §11.1).
func (d *decodeState) readVLQMulti() (uint64, error) {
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
