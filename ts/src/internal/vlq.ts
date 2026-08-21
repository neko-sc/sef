import { DecodeError } from '../errors.js';
import { Reader } from './reader.js';

export const MAX_VLQ = 0xffff_ffff;

export function encodeVLQ(value: number): Uint8Array {
	if (!Number.isInteger(value) || value < 0 || value > MAX_VLQ) {
		throw new RangeError('VLQ value must be an integer from 0 through 2^32-1');
	}

	const bytes = [value % 128];
	let remaining = Math.floor(value / 128);
	while (remaining > 0) {
		remaining--;
		bytes.unshift(0x80 + (remaining % 128));
		remaining = Math.floor(remaining / 128);
	}
	return Uint8Array.from(bytes);
}

export function decodeVLQ(reader: Reader): number {
	const first = reader.u8();
	if (first < 0x80) {
		return first;
	}

	let value = (first & 0x7f) + 1;
	for (let byteCount = 2; byteCount <= 5; byteCount++) {
		const byte = reader.u8();
		const group = byte & 0x7f;
		if (value > Math.floor((MAX_VLQ - group) / 128)) {
			throw new DecodeError(reader.offset, 'VLQ value exceeds maximum 2^32-1');
		}
		value = value * 128 + group;

		if ((byte & 0x80) === 0) {
			return value;
		}
		if (value === MAX_VLQ || byteCount === 5) {
			throw new DecodeError(reader.offset, 'VLQ value exceeds maximum 2^32-1');
		}
		value++;
	}

	throw new DecodeError(reader.offset, 'VLQ value exceeds maximum 2^32-1');
}
