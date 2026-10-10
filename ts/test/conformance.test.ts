import { readFileSync } from 'node:fs';
import { Time } from '@neko-sc/time';
import { UUID } from '@neko-sc/uuid';
import { describe, expect, test } from 'vitest';
import {
	any,
	array,
	bool,
	bytes,
	decode,
	DecodeError,
	duration,
	encode,
	EncodeError,
	float32,
	float64,
	int8,
	int16,
	int32,
	int64,
	map,
	option,
	raw,
	RawValue,
	string,
	timestamp,
	uint8,
	uint16,
	uint32,
	uint64,
	union,
	uuid,
	validate,
	type MapKeySchema,
	type Schema
} from '../src/index.js';
import { Reader } from '../src/internal/reader.js';
import { decodeVLQ, encodeVLQ } from '../src/internal/vlq.js';
import { parseHex } from './hex.js';

interface ValueNode {
	type: string;
	value?: unknown;
	bits?: string;
	value_hex?: string;
	seconds?: string;
	nanoseconds?: number | string;
	inner_type?: ValueNode;
	element_type?: ValueNode;
	elements?: ValueNode[];
	entries?: { key: ValueNode; value: ValueNode }[];
	variant?: string;
}

interface Vector {
	name: string;
	hex: string;
	value: ValueNode;
}

interface InvalidVector {
	name: string;
	hex: string;
}

interface VLQVector {
	value: string;
	hex: string;
}

interface InvalidVLQVector {
	hex: string;
	description: string;
}

interface LimitVector {
	name: string;
	hex: string;
	maxDepth: number;
	valid: boolean;
}

interface ConformanceVectors {
	revision: number;
	valid: Vector[];
	invalid: InvalidVector[];
	limits: LimitVector[];
	vlq: {
		valid: VLQVector[];
		invalid: InvalidVLQVector[];
	};
}

interface TypedVector {
	vector: Vector;
	schema: Schema<unknown>;
	value: unknown;
}

const vectors = JSON.parse(
	readFileSync(new URL('../../tests/vectors.json', import.meta.url), 'utf8')
) as ConformanceVectors;
const typedVectors: TypedVector[] = vectors.valid.flatMap((vector) => {
	try {
		const converted = convertNode(vector.value);
		return converted === undefined ? [] : [{ vector, ...converted }];
	} catch {
		return [];
	}
});
const nestedOptionVectors = vectors.valid.filter(
	({ value }) => value.type === 'option' && value.inner_type?.type === 'option'
);

function convertNode(node: ValueNode): { schema: Schema<unknown>; value: unknown } | undefined {
	switch (node.type) {
		case 'bool':
			return { schema: bool, value: node.value };
		case 'uint8':
			return { schema: uint8, value: Number(node.value) };
		case 'uint16':
			return { schema: uint16, value: Number(node.value) };
		case 'uint32':
			return { schema: uint32, value: Number(node.value) };
		case 'uint64':
			return { schema: uint64, value: BigInt(node.value as string) };
		case 'int8':
			return { schema: int8, value: Number(node.value) };
		case 'int16':
			return { schema: int16, value: Number(node.value) };
		case 'int32':
			return { schema: int32, value: Number(node.value) };
		case 'int64':
			return { schema: int64, value: BigInt(node.value as string) };
		case 'float32':
			return { schema: float32, value: floatFromBits(node.bits as string, 32) };
		case 'float64':
			return { schema: float64, value: floatFromBits(node.bits as string, 64) };
		case 'bytes':
			return {
				schema: bytes,
				value: parseCompactHex(node.value_hex as string)
			};
		case 'string':
			return { schema: string, value: node.value };
		case 'timestamp':
			return {
				schema: timestamp,
				value: Time.unix(BigInt(node.seconds as string), node.nanoseconds as number)
			};
		case 'duration':
			return { schema: duration, value: BigInt(node.nanoseconds as string) };
		case 'uuid':
			return {
				schema: uuid,
				value: new UUID(parseCompactHex(node.value_hex as string))
			};
		case 'option': {
			const convertedValue = node.value === null ? undefined : convertNode(node.value as ValueNode);
			const inner = convertedValue?.schema ?? schemaForDescriptor(node.inner_type as ValueNode);
			return {
				schema: option(inner as never),
				value: convertedValue?.value ?? null
			};
		}
		case 'array': {
			const elementType = node.element_type as ValueNode;
			const elements = node.elements ?? [];
			const element =
				elementType.type === 'union'
					? union(
							Object.fromEntries(
								elements.map((entry) => {
									const child = convertNode(entry.value as ValueNode);
									if (child === undefined) {
										throw new TypeError('unsupported union child');
									}
									return [entry.variant as string, child.schema];
								})
							) as never
						)
					: schemaForDescriptor(elementType);
			const schema = array(element as never) as Schema<unknown>;
			const values = elements.map((entry) => {
				const converted = convertNode(entry);
				if (converted === undefined) {
					throw new TypeError('unsupported array element');
				}
				return (node.element_type as ValueNode).type === 'any'
					? new RawValue(encodeUnknown(converted.schema, converted.value))
					: converted.value;
			});
			return { schema, value: values };
		}
		case 'map':
			return convertMap(node.entries ?? []);
		case 'union': {
			const child = convertNode(node.value as ValueNode);
			if (child === undefined) {
				return undefined;
			}
			const variant = node.variant as string;
			return {
				schema: union({ [variant]: child.schema as never }),
				value: { variant, value: child.value }
			};
		}
		default:
			return undefined;
	}
}

function schemaForDescriptor(node: ValueNode): Schema<unknown> {
	switch (node.type) {
		case 'any':
			return any;
		case 'map':
			return map(string, raw);
		case 'union':
			return union({ value: raw });
		case 'option':
			return option(schemaForDescriptor(node.inner_type as ValueNode) as never);
		case 'array':
			return array(schemaForDescriptor(node.element_type as ValueNode) as never);
		case 'bool':
			return bool;
		case 'uint8':
			return uint8;
		case 'uint16':
			return uint16;
		case 'uint32':
			return uint32;
		case 'uint64':
			return uint64;
		case 'int8':
			return int8;
		case 'int16':
			return int16;
		case 'int32':
			return int32;
		case 'int64':
			return int64;
		case 'float32':
			return float32;
		case 'float64':
			return float64;
		case 'bytes':
			return bytes;
		case 'string':
			return string;
		case 'timestamp':
			return timestamp;
		case 'duration':
			return duration;
		case 'uuid':
			return uuid;
		default:
			throw new TypeError(`unsupported descriptor ${node.type}`);
	}
}

function convertMap(
	entries: { key: ValueNode; value: ValueNode }[]
): { schema: Schema<unknown>; value: unknown } | undefined {
	if (entries.length === 0) {
		return { schema: map(string, raw), value: new Map() };
	}
	if (!entries.every(({ key }) => sameDescriptor(key, entries[0]!.key))) {
		return undefined;
	}
	const keySchema = schemaForDescriptor(entries[0]!.key) as MapKeySchema<unknown>;
	const homogeneousValues = entries.every(({ value }) => sameDescriptor(value, entries[0]!.value));
	const valueSchema = homogeneousValues ? schemaForDescriptor(entries[0]!.value) : raw;
	const value = new Map(
		entries.map((entry) => {
			const key = convertNode(entry.key)?.value;
			const convertedValue = convertNode(entry.value);
			if (convertedValue === undefined) {
				throw new TypeError('unsupported map value');
			}
			return [
				key,
				homogeneousValues
					? convertedValue.value
					: new RawValue(encodeUnknown(convertedValue.schema, convertedValue.value))
			];
		})
	);
	return { schema: map(keySchema, valueSchema), value };
}

function sameDescriptor(left: ValueNode, right: ValueNode): boolean {
	if (left.type !== right.type) {
		return false;
	}
	if (left.type === 'option') {
		return sameDescriptor(left.inner_type as ValueNode, right.inner_type as ValueNode);
	}
	if (left.type === 'array') {
		return sameDescriptor(left.element_type as ValueNode, right.element_type as ValueNode);
	}
	return true;
}

function encodeUnknown(schema: Schema<unknown>, value: unknown): Uint8Array {
	return encode(schema, value);
}

function floatFromBits(bits: string, width: 32 | 64): number {
	const view = new DataView(new ArrayBuffer(width / 8));
	if (width === 32) {
		view.setUint32(0, Number.parseInt(bits, 16), false);
		return view.getFloat32(0, false);
	}
	view.setBigUint64(0, BigInt(`0x${bits}`), false);
	return view.getFloat64(0, false);
}

function parseCompactHex(hex: string): Uint8Array {
	return hex === ''
		? new Uint8Array()
		: Uint8Array.from(hex.match(/../g) ?? [], (byte) => Number.parseInt(byte, 16));
}

function expectNativeEqual(actual: unknown, expected: unknown): void {
	if (actual instanceof RawValue && expected instanceof RawValue) {
		expect(actual.equals(expected)).toBe(true);
		return;
	}
	if (actual instanceof Time && expected instanceof Time) {
		expect(actual.equals(expected)).toBe(true);
		return;
	}
	if (actual instanceof UUID && expected instanceof UUID) {
		expect(actual.equals(expected)).toBe(true);
		return;
	}
	if (actual instanceof Uint8Array && expected instanceof Uint8Array) {
		expect(actual).toEqual(expected);
		return;
	}
	if (actual instanceof Map && expected instanceof Map) {
		const actualEntries = [...actual];
		const expectedEntries = [...expected];
		expect(actualEntries).toHaveLength(expectedEntries.length);
		for (let index = 0; index < actualEntries.length; index++) {
			expectNativeEqual(actualEntries[index]![0], expectedEntries[index]![0]);
			expectNativeEqual(actualEntries[index]![1], expectedEntries[index]![1]);
		}
		return;
	}
	if (Array.isArray(actual) && Array.isArray(expected)) {
		expect(actual).toHaveLength(expected.length);
		for (let index = 0; index < actual.length; index++) {
			expectNativeEqual(actual[index], expected[index]);
		}
		return;
	}
	if (isPlainObject(actual) && isPlainObject(expected)) {
		expect(Object.keys(actual)).toEqual(Object.keys(expected));
		for (const key of Object.keys(expected)) {
			expectNativeEqual(actual[key], expected[key]);
		}
		return;
	}
	expect(Object.is(actual, expected)).toBe(true);
}

function isPlainObject(value: unknown): value is Record<string, unknown> {
	return (
		typeof value === 'object' && value !== null && Object.getPrototypeOf(value) === Object.prototype
	);
}

describe('revision 1 conformance vectors', () => {
	test('uses revision 1 vectors', () => {
		expect(vectors.revision).toBe(1);
	});

	test.each(vectors.invalid)('rejects invalid vector $name', ({ hex }) => {
		const input = parseHex(hex);
		expect(() => validate(input)).toThrow(DecodeError);
		expect(() => decode(raw, input)).toThrow(DecodeError);
	});

	test.each(vectors.limits)(
		'applies maxDepth to limit vector $name',
		({ hex, maxDepth, valid }) => {
			const input = parseHex(hex);
			const options = { maxDepth };
			const unlimited = new RawValue(input, { maxDepth: 64 });
			if (valid) {
				expect(() => validate(input, options)).not.toThrow();
				expect(decode(raw, input, options).bytes).toEqual(input);
				expect(encode(raw, unlimited, options)).toEqual(input);
				expect(encode(raw, decode(raw, input, { maxDepth: 64 }), options)).toEqual(input);
			} else {
				expect(() => validate(input, options)).toThrow(DecodeError);
				expect(() => decode(raw, input, options)).toThrow(DecodeError);
				expect(() => new RawValue(input, options)).toThrow(DecodeError);
				expect(() => encode(raw, unlimited, options)).toThrow(EncodeError);
				expect(() => encode(raw, decode(raw, input, { maxDepth: 64 }), options)).toThrow(
					EncodeError
				);
			}
		}
	);

	test.each(vectors.valid)('validates valid vector $name', ({ hex }) => {
		expect(() => validate(parseHex(hex))).not.toThrow();
	});

	test.each(typedVectors)('typed encoding matches $vector.name', ({ vector, schema, value }) => {
		expect(encodeUnknown(schema, value)).toEqual(parseHex(vector.hex));
	});

	test.each(typedVectors)('typed decoding matches $vector.name', ({ vector, schema, value }) => {
		expectNativeEqual(decode(schema, parseHex(vector.hex)), value);
	});

	test.each(typedVectors)('typed round-trip preserves $vector.name', ({ vector, schema }) => {
		const input = parseHex(vector.hex);
		expect(encodeUnknown(schema, decode(schema, input))).toEqual(input);
	});

	test('fully types at least 90% of valid vectors', () => {
		const typedNames = new Set(typedVectors.map(({ vector }) => vector.name));
		expect({
			count: typedVectors.length,
			skipped: vectors.valid.filter(({ name }) => !typedNames.has(name)).map(({ name }) => name)
		}).toEqual({
			count: 74,
			skipped: [
				'option-nested-some-some',
				'option-nested-some-none',
				'option-nested-none',
				'map-key-grouping-shortlex',
				'map-bytes-string-keys'
			]
		});
		expect(typedVectors.length / vectors.valid.length).toBeGreaterThanOrEqual(0.9);
	});

	test.each(nestedOptionVectors)(
		'rejects nested option schema for $name while validating its wire value',
		({ value, hex }) => {
			expect(() => schemaForDescriptor(value)).toThrow();
			expect(() => validate(parseHex(hex))).not.toThrow();
		}
	);

	test.each(vectors.vlq.valid)('encodes and decodes VLQ $value', ({ value, hex }) => {
		const numericValue = Number(value);
		expect(encodeVLQ(numericValue)).toEqual(parseHex(hex));

		const reader = new Reader(parseHex(hex));
		expect(decodeVLQ(reader)).toBe(numericValue);
		expect(reader.remaining()).toBe(0);
	});

	test.each(vectors.vlq.invalid)('rejects invalid VLQ: $description', ({ hex }) => {
		expect(() => decodeVLQ(new Reader(parseHex(hex)))).toThrow(DecodeError);
	});
});
