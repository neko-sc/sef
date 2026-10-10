import { describe, expect, test } from 'vitest';
import { decode, DecodeError, encode, map, string, uint8, union, validate } from '../src/index.js';
import { parseHex } from './hex.js';

describe('canonical validation', () => {
	test.each(['20 01 00 C0 7F', '21 01 00 00 00 00 00 F8 7F'])(
		'rejects non-canonical NaN %s',
		(hex) => {
			expect(() => validate(parseHex(hex))).toThrow(DecodeError);
		}
	);

	test.each(['20 00 00 00 80', '21 00 00 00 00 00 00 00 80'])('rejects negative zero %s', (hex) => {
		expect(() => validate(parseHex(hex))).toThrow(DecodeError);
	});

	test('rejects malformed UTF-8', () => {
		expect(() => validate(parseHex('31 02 C0 80'))).toThrow(DecodeError);
	});

	test('rejects trailing bytes', () => {
		expect(() => validate(parseHex('01 01 00'))).toThrow(DecodeError);
	});

	test('rejects empty input', () => {
		expect(() => validate(parseHex(''))).toThrow(DecodeError);
	});

	test('enforces the depth limit', () => {
		expect(() => validate(parseHex('40 40 11 00'), { maxDepth: 1 })).toThrow(DecodeError);
	});

	test('uses default decode limits when omitted', () => {
		expect(() => validate(parseHex('10 00'))).not.toThrow();
	});

	test('rejects non-positive and invalid decode limits', () => {
		for (const name of ['maxDepth', 'maxElements', 'maxTotalElements', 'maxByteLength'] as const) {
			for (const value of [Number.NaN, Number.POSITIVE_INFINITY, -1, 0, 1.5]) {
				expect(() => validate(parseHex('10 00'), { [name]: value })).toThrowError(
					new RangeError(`${name} must be a positive finite integer`)
				);
			}
		}
	});

	test('enforces a cumulative container and element budget', () => {
		const input = parseHex('40 40 11 08 00 00 00 00 00 00 00 00');
		expect(() => validate(input, { maxElements: 8 })).toThrow(DecodeError);
		expect(() => validate(input, { maxElements: 8, maxTotalElements: 17 })).not.toThrow();
	});

	test('rejects unknown tags', () => {
		expect(() => validate(parseHex('C3'))).toThrow(DecodeError);
	});

	test('rejects array(uint8) descriptors', () => {
		expect(() => validate(parseHex('40 10 00'))).toThrow(DecodeError);
	});

	test('rejects option(any) descriptors', () => {
		expect(() => validate(parseHex('03 02 00'))).toThrow(DecodeError);
	});

	test('rejects out-of-order map keys', () => {
		expect(() => validate(parseHex('41 02 31 01 62 01 00 31 01 61 01 00'))).toThrow(DecodeError);
	});

	test('rejects duplicate map keys', () => {
		expect(() => validate(parseHex('41 02 31 01 61 01 00 31 01 61 01 01'))).toThrow(DecodeError);
	});

	test('keeps a leading byte order mark in strings, map keys, and union variant names', () => {
		const bytes = parseHex('31 04 EF BB BF 61');
		expect(decode(string, bytes)).toBe('\uFEFFa');
		expect(encode(string, decode(string, bytes))).toEqual(bytes);

		const keys = map(string, uint8);
		const entries = new Map([
			['a', 1],
			['\uFEFFa', 2]
		]);
		expect(decode(keys, encode(keys, entries))).toEqual(entries);

		const variants = union({ a: uint8 });
		expect(() => decode(variants, parseHex('42 04 EF BB BF 61 10 01'))).toThrow(
			/unknown union variant/
		);
	});

	test.each([
		[['é', 'aa']],
		[['世', 'zz', 'a']],
		[['\u{10000}', '�', 'b']],
		[['你好世界你好世界-long-key-example-example-example', 'z', 'é']]
	])('encodes non-ASCII string map keys in canonical byte order %#', (keys) => {
		const schema = map(string, uint8);
		const value = new Map(keys.map((key, index) => [key, index]));
		const bytes = encode(schema, value);
		expect(() => validate(bytes)).not.toThrow();
		expect(decode(schema, bytes)).toEqual(value);
	});
});
