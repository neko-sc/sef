import { describe, expect, test } from 'vitest';
import {
	any,
	array,
	decode,
	DecodeError,
	encode,
	EncodeError,
	field,
	lazy,
	map,
	option,
	raw,
	RawValue,
	string,
	struct,
	uint8,
	uint16,
	union,
	validate,
	type Schema
} from '../src/index.js';
import { parseHex } from './hex.js';

function nestedArrays(levels: number): Schema<unknown> {
	let schema: Schema<unknown> = uint16;
	for (let level = 0; level < levels; level++) {
		schema = array(schema as never);
	}
	return schema;
}

function accepts(run: () => unknown): boolean {
	try {
		run();
		return true;
	} catch (error) {
		if (error instanceof EncodeError || error instanceof DecodeError) {
			return false;
		}
		throw error;
	}
}

interface Case {
	name: string;
	schema: Schema<unknown>;
	value: unknown;
}

const node: Schema<unknown> = lazy(() =>
	struct({ children: array(node as never), label: option(string) })
);

const cases: Case[] = [
	{
		name: 'option in maps',
		schema: map(string, map(string, option(uint8))),
		value: new Map([['a', new Map([['b', null]])]])
	},
	{ name: 'array of options', schema: array(option(map(string, uint8))), value: [null, new Map()] },
	{ name: 'empty nested arrays', schema: nestedArrays(4), value: [] },
	{ name: 'nested arrays', schema: nestedArrays(3), value: [[[1]], []] },
	{
		name: 'union chain',
		schema: union({ a: union({ b: option(array(uint16)) }) }),
		value: { variant: 'a', value: { variant: 'b', value: [] } }
	},
	{
		name: 'recursive struct',
		schema: node,
		value: { children: [{ children: [], label: 'x' }], label: null }
	},
	{
		name: 'struct with deep field head',
		schema: struct({ deep: field(nestedArrays(5), 'd') }),
		value: { deep: [] }
	},
	{
		name: 'raw at depth',
		schema: map(string, array(any)),
		value: new Map([['a', [new RawValue(parseHex('41 01 31 01 61 03 41 01 00'))]]])
	}
];

describe('depth limits (RFC 10.2)', () => {
	test.each(cases)('encode and decode agree for $name at every limit', ({ schema, value }) => {
		const full = encode(schema, value, { maxDepth: 64 });
		for (let maxDepth = 1; maxDepth <= 10; maxDepth++) {
			const encoded = accepts(() => encode(schema, value, { maxDepth }));
			const validated = accepts(() => validate(full, { maxDepth }));
			const decoded = accepts(() => decode(schema, full, { maxDepth }));
			expect({ maxDepth, encoded, decoded }).toEqual({
				maxDepth,
				encoded: validated,
				decoded: validated
			});
			if (encoded) {
				expect(encode(schema, value, { maxDepth })).toEqual(full);
			}
		}
	});

	test('counts option None and Some as one level', () => {
		const schema = map(string, option(uint8));
		expect(() => encode(schema, new Map([['a', null]]), { maxDepth: 1 })).toThrow(EncodeError);
		expect(encode(schema, new Map([['a', null]]), { maxDepth: 2 })).toEqual(
			parseHex('41 01 31 01 61 03 10 00')
		);
		expect(() => decode(schema, parseHex('41 01 31 01 61 03 10 00'), { maxDepth: 1 })).toThrow(
			DecodeError
		);
	});

	test('limits value-head nesting separately from value depth', () => {
		const input = parseHex('41 01 31 01 61 41 01 31 01 61 03 03 03 10 00');
		expect(() => validate(input, { maxDepth: 3 })).not.toThrow();
		expect(() => validate(input, { maxDepth: 2 })).toThrow(DecodeError);
		expect(() => decode(nestedArrays(3), parseHex('40 40 40 11 00'), { maxDepth: 2 })).toThrow(
			DecodeError
		);
	});

	test('accounts raw values at the depth where they are embedded', () => {
		const inner = new RawValue(parseHex('41 01 31 01 61 41 00'));
		const schema = map(string, raw);
		expect(() => encode(schema, new Map([['a', inner]]), { maxDepth: 2 })).toThrow(EncodeError);
		expect(encode(schema, new Map([['a', inner]]), { maxDepth: 3 })).toEqual(
			parseHex('41 01 31 01 61 41 01 31 01 61 41 00')
		);
		const decoded = decode(raw, parseHex('40 40 40 11 00'), { maxDepth: 3 });
		expect(() => encode(raw, decoded, { maxDepth: 2 })).toThrow(EncodeError);
	});

	test('copies raw bytes independently of a Node Buffer source', () => {
		const shallow = parseHex('31 05 78 78 78 78 78');
		const deep = parseHex('41 01 31 01 61 41 00');
		const constructedSource = Buffer.from(shallow);
		const decodedSource = Buffer.from(shallow);
		const values = [new RawValue(constructedSource), decode(raw, decodedSource)];
		constructedSource.set(deep);
		decodedSource.set(deep);
		for (const value of values) {
			expect(value.bytes).toEqual(shallow);
			expect(encode(raw, value, { maxDepth: 1 })).toEqual(shallow);
		}
	});

	test('honors limits above the default', () => {
		const schema: Schema<unknown> = lazy(() => map(string, schema));
		let value = new Map<string, unknown>();
		for (let level = 0; level < 40; level++) {
			value = new Map([['a', value]]);
		}

		expect(() => encode(schema, value)).toThrow(EncodeError);
		const encoded = encode(schema, value, { maxDepth: 41 });
		expect(() => validate(encoded, { maxDepth: 41 })).not.toThrow();
		expect(decode(schema, encoded, { maxDepth: 41 })).toEqual(value);
		expect(() => decode(schema, encoded, { maxDepth: 40 })).toThrow(DecodeError);
	});

	test('detects cycles under any limit', () => {
		const schema: Schema<unknown> = lazy(() => map(string, schema));
		const cyclic = new Map<string, unknown>();
		cyclic.set('a', cyclic);
		expect(() => encode(schema, cyclic)).toThrow(EncodeError);
		expect(() => encode(schema, cyclic, { maxDepth: 1_000_000 })).toThrow(/circular reference/);
	});

	test('rejects an infinitely nested descriptor without looping', () => {
		const schema: Schema<unknown> = array(lazy(() => schema));
		expect(() => encode(schema, [])).toThrow(EncodeError);
	});

	test('limits a deep finite descriptor without overflowing the stack', () => {
		let schema: Schema<unknown> = uint16;
		for (let level = 0; level < 5000; level++) {
			const child = schema;
			schema = array(lazy(() => child) as never);
		}
		const input = new Uint8Array(5002).fill(0x40);
		input.set([0x11, 0x00], 5000);

		expect(() => encode(schema, [], { maxDepth: 32 })).toThrowError(
			new EncodeError('descriptor nesting exceeds depth limit 32')
		);
		expect(() => decode(schema, input, { maxDepth: 32 })).toThrowError(
			new DecodeError(0, 'descriptor nesting exceeds depth limit 32')
		);
		expect(() => validate(input, { maxDepth: 32 })).toThrowError(
			new DecodeError(33, 'descriptor nesting exceeds depth limit 32')
		);
		expect(encode(schema, [], { maxDepth: 5000 })).toEqual(input);
		expect(decode(schema, input, { maxDepth: 5000 })).toEqual([]);
		expect(() => validate(input, { maxDepth: 5000 })).not.toThrow();
	});

	test('reads a long descriptor chain under a raised limit without overflowing the stack', () => {
		let schema: Schema<unknown> = uint16;
		for (let level = 0; level < 100_000; level++) {
			const child = schema;
			schema = array(lazy(() => child) as never);
		}
		const input = new Uint8Array(100_002).fill(0x40);
		input.set([0x11, 0x00], 100_000);

		expect(encode(schema, [], { maxDepth: 100_000 })).toEqual(input);
		expect(decode(schema, input, { maxDepth: 100_000 })).toEqual([]);
		expect(() => validate(input, { maxDepth: 100_000 })).not.toThrow();
		expect(() => validate(input, { maxDepth: 99_999 })).toThrowError(
			new DecodeError(100_000, 'descriptor nesting exceeds depth limit 99999')
		);
	});

	test('limits deeply nested structs without overflowing the stack', () => {
		let schema: Schema<unknown> = uint16;
		let value: unknown = 1;
		for (let level = 0; level < 5000; level++) {
			schema = struct({ next: schema });
			value = { next: value };
		}
		let shallow: Schema<unknown> = uint16;
		let shallowValue: unknown = 1;
		for (let level = 0; level < 33; level++) {
			shallow = struct({ next: shallow });
			shallowValue = { next: shallowValue };
		}
		const input = encode(shallow, shallowValue, { maxDepth: 33 });

		expect(() => encode(schema, value, { maxDepth: 32 })).toThrowError(
			new EncodeError('nesting exceeds depth limit 32', Array<string>(32).fill('next'))
		);
		expect(() => decode(schema, input, { maxDepth: 32 })).toThrowError(
			/nesting exceeds depth limit 32/
		);
		expect(() => decode(schema, input, { maxDepth: 32 })).toThrow(DecodeError);
	});

	test('rejects invalid encode limits', () => {
		for (const value of [Number.NaN, Number.POSITIVE_INFINITY, -1, 0, 1.5]) {
			expect(() => encode(uint8, 1, { maxDepth: value })).toThrowError(
				new RangeError('maxDepth must be a positive finite integer')
			);
		}
	});
});
