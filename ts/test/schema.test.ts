import { Time } from '@neko-sc/time';
import { UUID } from '@neko-sc/uuid';
import { describe, expect, expectTypeOf, test } from 'vitest';
import {
	any,
	array,
	bool,
	bytes,
	decode,
	DecodeError,
	encode,
	EncodeError,
	f32,
	field,
	float32,
	int8,
	int16,
	int32,
	int64,
	key,
	lazy,
	map,
	option,
	raw,
	RawValue,
	string,
	struct,
	timestamp,
	uint8,
	uint16,
	uint32,
	uint64,
	uuid,
	type Infer
} from '../src/index.js';
import { parseHex } from './hex.js';

describe('schema combinators', () => {
	test('builds inferred composite types', () => {
		const schema = struct({
			active: bool,
			count: uint32,
			name: option(string),
			tags: array(string),
			values: map(uint16, int64)
		});
		void schema;
		expectTypeOf<Infer<typeof schema>>().toEqualTypeOf<{
			active: boolean;
			count: number;
			name: string | null;
			tags: string[];
			values: Map<number, bigint>;
		}>();
	});

	test('rejects forbidden compositions at runtime', () => {
		expect(() => option(option(string) as never)).toThrow(EncodeError);
		expect(() => option(any as never)).toThrow(EncodeError);
		expect(() => option(raw as never)).toThrow(EncodeError);
		expect(() => array(uint8 as never)).toThrow(EncodeError);
		expect(() => array(raw as never)).toThrow(EncodeError);
	});

	test('rejects descriptor-only any as a map key, map value, or struct field', () => {
		expect(() => map(any as never, raw)).toThrowError(
			new EncodeError('type any is not a valid map key')
		);
		expect(() => map(string, any)).toThrowError(
			new EncodeError('map value schema any is descriptor-only; use raw')
		);
		const fieldError = new EncodeError(
			'struct field "dynamic" schema any is descriptor-only; use raw'
		);
		expect(() => struct({ dynamic: any })).toThrowError(fieldError);
		expect(() => struct({ dynamic: field(any, 'd') })).toThrowError(fieldError);
		expect(() => struct({ dynamic: field(any, key(uint8, 1)) })).toThrowError(fieldError);
	});

	test('rejects forged schema lookalikes', () => {
		const forged = { kind: 'uint8', descriptor: Uint8Array.of(0x10) } as never;
		expect(() => encode(forged, 1)).toThrow(TypeError);
		expect(() => decode(forged, parseHex('10 01'))).toThrow(TypeError);
	});

	test('round-trips recursive lazy schemas and resolves once', () => {
		interface Node {
			name: string;
			children: Node[];
		}
		let runs = 0;
		const holder: { node?: import('../src/index.js').Schema<Node> } = {};
		const deferred = lazy<Node>(() => {
			runs++;
			return holder.node as import('../src/index.js').Schema<Node>;
		});
		const node = struct({ name: string, children: array(deferred) });
		holder.node = node;
		const value = { name: 'root', children: [{ name: 'leaf', children: [] }] };

		expect(runs).toBe(0);
		expect(decode(node, encode(node, value))).toEqual(value);
		expect(runs).toBe(1);
		expect(encode(node, value)).toEqual(encode(node, value));
		expect(runs).toBe(1);
	});

	test('supports lazy schemas in option and map values', () => {
		const optional = option(lazy(() => string));
		const values = map(
			string,
			lazy(() => uint8)
		);
		expect(decode(optional, encode(optional, 'x'))).toBe('x');
		expect(decode(values, encode(values, new Map([['x', 1]])))).toEqual(new Map([['x', 1]]));
	});

	test('rejects invalid lazy resolution', () => {
		const self: import('../src/index.js').Schema<string> = lazy(() => self);
		expect(() => encode(self, 'x')).toThrow(EncodeError);
		expect(() =>
			encode(
				lazy(() => ({}) as never),
				'x'
			)
		).toThrow(TypeError);
		expect(() => encode(option(lazy(() => any)), null)).toThrow(EncodeError);
		expect(() => encode(array(lazy(() => uint8)), [])).toThrow(EncodeError);
		const failure = new Error('factory failed');
		expect(() =>
			encode(
				lazy(() => {
					throw failure;
				}),
				'x'
			)
		).toThrow(failure);
	});

	test('supports renamed and integer struct wire keys', () => {
		const schema = struct({
			name: field(string, 'WireName'),
			u8: field(uint8, key(uint8, 1)),
			u16: field(uint8, key(uint16, 1)),
			u32: field(uint8, key(uint32, 1)),
			u64: field(uint8, key(uint64, 1n)),
			i8: field(uint8, key(int8, -1)),
			i16: field(uint8, key(int16, -1)),
			i32: field(uint8, key(int32, -1)),
			i64: field(uint8, key(int64, -1n))
		});
		const value = { name: 'x', u8: 1, u16: 2, u32: 3, u64: 4, i8: 5, i16: 6, i32: 7, i64: 8 };
		const encoded = encode(schema, value);

		expect(encoded[2]).toBe(0x10);
		expect(decode(schema, encoded)).toEqual(value);
		expect(encoded).toContain(0x31);
	});

	test('sorts mixed integer and string struct keys canonically', () => {
		const schema = struct({ text: field(uint8, 'a'), integer: field(uint8, key(uint16, 1)) });
		expect(encode(schema, { text: 2, integer: 1 })).toEqual(
			parseHex('41 02 11 01 00 10 01 31 01 61 10 02')
		);
	});

	test('rejects duplicate and invalid struct wire keys', () => {
		expect(() => struct({ first: field(uint8, 'same'), second: field(string, 'same') })).toThrow(
			EncodeError
		);
		expect(() => key(float32 as never, 1)).toThrow(EncodeError);
		expect(() => key(uint8, 256)).toThrow(EncodeError);
	});

	test('encodes struct fields in wire-key order, not declaration order', () => {
		const schema = struct({ ab: uint8, z: uint8, a: uint8 });
		expect(encode(schema, { ab: 3, z: 2, a: 1 })).toEqual(
			parseHex('41 03 31 01 61 10 01 31 01 7A 10 02 31 02 61 62 10 03')
		);
	});

	test('rejects missing and undefined struct fields with paths', () => {
		const schema = struct({ name: string });
		expect(() => encode(schema, {} as never)).toThrow(EncodeError);
		try {
			encode(schema, { name: undefined as never });
		} catch (error) {
			expect(error).toBeInstanceOf(EncodeError);
			expect((error as EncodeError).path).toEqual(['name']);
		}
	});

	test('round-trips __proto__ as an own struct property', () => {
		const schema = struct({ ['__proto__']: string, ordinary: uint8 });
		const value = { ['__proto__']: 'safe', ordinary: 1 };
		const decoded = decode(schema, encode(schema, value));

		expect(Object.hasOwn(decoded, '__proto__')).toBe(true);
		expect(decoded.__proto__).toBe('safe');
		expect(Object.getPrototypeOf(decoded)).toBe(Object.prototype);
	});

	test('sorts encoded map keys including little-endian integers', () => {
		const schema = map(uint16, uint8);
		expect(
			encode(
				schema,
				new Map([
					[1, 1],
					[256, 0]
				])
			)
		).toEqual(parseHex('41 02 11 00 01 10 00 11 01 00 10 01'));
	});

	test('checks float32 exactness and accepts explicit narrowing', () => {
		expect(() => encode(float32, 0.1)).toThrow(EncodeError);
		expect(encode(float32, f32(0.1))).toEqual(parseHex('20 CD CC CC 3D'));
	});

	test('canonicalizes floating negative zero and NaN', () => {
		expect(encode(float32, -0)).toEqual(parseHex('20 00 00 00 00'));
		expect(encode(float32, Number.NaN)).toEqual(parseHex('20 00 00 C0 7F'));
	});

	test('round-trips scalar wrappers defensively', () => {
		const value = Time.unix(-1n, 999_999_999);
		expect(decode(timestamp, encode(timestamp, value)).equals(value)).toBe(true);

		const identifier = new UUID('550E8400-E29B-41D4-A716-446655440000');
		expect(identifier.toString()).toBe('550e8400-e29b-41d4-a716-446655440000');
		expect(decode(uuid, encode(uuid, identifier)).equals(identifier)).toBe(true);

		const source = identifier.bytes;
		source[0] = 0;
		expect(identifier.toString()).toBe('550e8400-e29b-41d4-a716-446655440000');
	});

	test('accepts timestamp seconds only within the int64 range', () => {
		expect(encode(timestamp, Time.unix(-(2n ** 63n)))).toEqual(
			parseHex('C0 00 00 00 00 00 00 00 80 00 00 00 00')
		);
		expect(encode(timestamp, Time.unix(2n ** 63n - 1n))).toEqual(
			parseHex('C0 FF FF FF FF FF FF FF 7F 00 00 00 00')
		);

		const schema = struct({ at: timestamp });
		for (const seconds of [-(2n ** 63n) - 1n, 2n ** 63n]) {
			expect(() => encode(schema, { at: Time.unix(seconds) })).toThrow(
				expect.objectContaining({ name: EncodeError.name, path: ['at'] })
			);
		}
	});

	test('raw values validate and copy their bytes', () => {
		const source = parseHex('31 01 78');
		const value = new RawValue(source);
		source[2] = 0;
		expect(value.bytes).toEqual(parseHex('31 01 78'));
		expect(decode(raw, encode(raw, value)).equals(value)).toBe(true);
		expect(() => new RawValue(parseHex('01 02'))).toThrow(DecodeError);
	});

	test('array(any) carries complete raw values', () => {
		const schema = array(any);
		const values = [new RawValue(encode(uint8, 1)), new RawValue(encode(string, 'x'))];
		expect(encode(schema, values)).toEqual(parseHex('40 02 02 10 01 31 01 78'));
		const decoded = decode(schema, encode(schema, values));
		expect(decoded[0]?.equals(values[0]!)).toBe(true);
		expect(decoded[1]?.equals(values[1]!)).toBe(true);
	});

	test('bytes round-trip with defensive decode ownership', () => {
		const encoded = encode(bytes, Uint8Array.of(1, 2));
		const decoded = decode(bytes, encoded);
		decoded[0] = 9;
		expect(encoded).toEqual(parseHex('30 02 01 02'));
	});

	test('decoded bytes stay independent of a Node Buffer input', () => {
		const fieldSource = Buffer.from(encode(bytes, Uint8Array.of(1, 2)));
		const decodedField = decode(bytes, fieldSource);
		fieldSource.fill(0);
		expect(decodedField).toEqual(Uint8Array.of(1, 2));

		const schema = map(bytes, uint8);
		const keySource = Buffer.from(encode(schema, new Map([[Uint8Array.of(1, 2), 3]])));
		const decodedMap = decode(schema, keySource);
		keySource.fill(0);
		expect([...decodedMap.keys()]).toEqual([Uint8Array.of(1, 2)]);
	});

	test('decoded strings stay independent of a mutated Node Buffer input', () => {
		const source = Buffer.from(encode(string, 'q1w2e'));
		expect(decode(string, source)).toBe('q1w2e');
		source.set(new TextEncoder().encode('Z'), 3);
		expect(decode(string, encode(string, 'qZw2e'))).toBe('qZw2e');
	});
});
