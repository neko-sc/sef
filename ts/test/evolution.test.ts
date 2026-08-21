import { describe, expect, test } from 'vitest';
import {
	decode,
	DecodeError,
	encode,
	field,
	key,
	option,
	raw,
	RawValue,
	string,
	struct,
	uint8
} from '../src/index.js';
import { parseHex } from './hex.js';

describe('schema evolution', () => {
	test('skips fully validated unknown keys by default', () => {
		const writerSchema = struct({ known: uint8, unknown: string });
		const readerSchema = struct({ known: uint8 });
		expect(decode(readerSchema, encode(writerSchema, { known: 1, unknown: 'x' }))).toEqual({
			known: 1
		});
	});

	test('skips an unknown integer wire key', () => {
		const writerSchema = struct({
			known: field(uint8, 'known'),
			unknown: field(string, key(uint8, 1))
		});
		const readerSchema = struct({ known: uint8 });
		expect(decode(readerSchema, encode(writerSchema, { known: 1, unknown: 'x' }))).toEqual({
			known: 1
		});
	});

	test('decodes evolved __proto__ as an own struct property', () => {
		const writerSchema = struct({ extra: uint8, ['__proto__']: string });
		const readerSchema = struct({ ['__proto__']: string });
		const decoded = decode(readerSchema, encode(writerSchema, { extra: 1, ['__proto__']: 'safe' }));

		expect(Object.hasOwn(decoded, '__proto__')).toBe(true);
		expect(decoded.__proto__).toBe('safe');
		expect(Object.getPrototypeOf(decoded)).toBe(Object.prototype);
	});

	test('rejects unknown keys when configured', () => {
		const writerSchema = struct({ known: uint8, unknown: string });
		const readerSchema = struct({ known: uint8 });
		expect(() =>
			decode(readerSchema, encode(writerSchema, { known: 1, unknown: 'x' }), {
				rejectUnknownKeys: true
			})
		).toThrow(DecodeError);
	});

	test('rejects missing required fields', () => {
		const writerSchema = struct({ known: uint8 });
		const readerSchema = struct({ known: uint8, required: string });
		expect(() => decode(readerSchema, encode(writerSchema, { known: 1 }))).toThrow(DecodeError);
	});

	test('writes None fields explicitly', () => {
		const schema = struct({ name: option(string) });
		expect(encode(schema, { name: null })).toEqual(parseHex('41 01 31 04 6E 61 6D 65 03 31 00'));
	});

	test('passes raw content through byte-for-byte', () => {
		const content = new RawValue(encode(struct({ future: string }), { future: 'value' }));
		const envelope = struct({ content: raw });
		const decoded = decode(envelope, encode(envelope, { content }));
		expect(decoded.content.equals(content)).toBe(true);
		expect(decoded.content.bytes).toEqual(content.bytes);
	});
});
