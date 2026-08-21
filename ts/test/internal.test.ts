import { describe, expect, test } from 'vitest';
import { decode, encode, field, key, string, struct, uint8, uint16 } from '../src/index.js';
import { setStructCodegenFallbackForTest as setDecodeStructCodegenFallbackForTest } from '../src/internal/decode.js';
import { setStructCodegenFallbackForTest as setEncodeStructCodegenFallbackForTest } from '../src/internal/encode.js';
import { acquireWriter, releaseWriter, Writer } from '../src/internal/writer.js';

describe('internal resource handling', () => {
	test('recovers after an encoded result slab is transferred', () => {
		const first = encode(uint8, 1);
		structuredClone(first.buffer, { transfer: [first.buffer] });

		expect(encode(uint8, 2)).toEqual(Uint8Array.of(0x10, 0x02));
	});

	test('does not pool oversized writers', () => {
		const writer = new Writer();
		writer.reserve((1 << 20) + 1);
		releaseWriter(writer);
		const acquired = acquireWriter();

		expect(acquired).not.toBe(writer);
		releaseWriter(acquired);
	});

	test('struct codegen fallbacks match generated plans', () => {
		const value = { ['__proto__']: 'safe', count: 3 };
		const generatedSchema = struct({ ['__proto__']: string, count: uint8 });
		const generated = encode(generatedSchema, value);
		expect(decode(generatedSchema, generated)).toEqual(value);

		setEncodeStructCodegenFallbackForTest(true);
		setDecodeStructCodegenFallbackForTest(true);
		try {
			const fallbackSchema = struct({
				['__proto__']: string,
				count: field(uint8, key(uint16, 1))
			});
			const generatedIntegerSchema = struct({
				['__proto__']: string,
				count: field(uint8, key(uint16, 1))
			});
			setEncodeStructCodegenFallbackForTest(false);
			setDecodeStructCodegenFallbackForTest(false);
			const generatedInteger = encode(generatedIntegerSchema, value);
			setEncodeStructCodegenFallbackForTest(true);
			setDecodeStructCodegenFallbackForTest(true);
			const fallback = encode(fallbackSchema, value);
			const decoded = decode(fallbackSchema, fallback);

			expect(fallback).toEqual(generatedInteger);
			expect(decoded).toEqual(value);
			expect(Object.hasOwn(decoded, '__proto__')).toBe(true);
			expect(Object.getPrototypeOf(decoded)).toBe(Object.prototype);
		} finally {
			setEncodeStructCodegenFallbackForTest(false);
			setDecodeStructCodegenFallbackForTest(false);
		}
	});
});
