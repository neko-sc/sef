import { describe, expect, test } from 'vitest';
import { DecodeError } from '../src/errors.js';
import { Reader } from '../src/internal/reader.js';
import { decodeVLQ, encodeVLQ } from '../src/internal/vlq.js';
import { parseHex } from './hex.js';

const boundaries = [
	[0, '00'],
	[127, '7F'],
	[128, '80 00'],
	[16_511, 'FF 7F'],
	[16_512, '80 80 00'],
	[0xffff_ffff, '8E FE FE FE 7F']
] as const;

describe('VLQ', () => {
	test.each(boundaries)('encodes and decodes %i', (value, hex) => {
		expect(encodeVLQ(value)).toEqual(parseHex(hex));

		const reader = new Reader(parseHex(hex));
		expect(decodeVLQ(reader)).toBe(value);
		expect(reader.remaining()).toBe(0);
	});

	test('rejects values above 2^32-1', () => {
		expect(() => encodeVLQ(0x1_0000_0000)).toThrow(RangeError);
	});

	test('rejects truncation', () => {
		expect(() => decodeVLQ(new Reader(parseHex('80')))).toThrow(DecodeError);
	});

	test('rejects hostile continuation streams', () => {
		expect(() => decodeVLQ(new Reader(parseHex('FF FF FF FF FF FF FF FF')))).toThrow(DecodeError);
	});
});
