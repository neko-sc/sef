import type { Duration, Time } from '@neko-sc/time';
import type { UUID } from '@neko-sc/uuid';
import { EncodeError } from './errors.js';
import { compareEncodedBytes } from './internal/map.js';
import {
	descriptorForSchema,
	metaFor,
	registerSchema,
	resolveLazySchema,
	tryMetaFor,
	type InternalField,
	type ScalarKind
} from './internal/schema-meta.js';
import {
	TYPE_ANY,
	TYPE_BOOL,
	TYPE_BYTES,
	TYPE_DURATION,
	TYPE_FLOAT32,
	TYPE_FLOAT64,
	TYPE_INT8,
	TYPE_INT16,
	TYPE_INT32,
	TYPE_INT64,
	TYPE_STRING,
	TYPE_TIMESTAMP,
	TYPE_UINT8,
	TYPE_UINT16,
	TYPE_UINT32,
	TYPE_UINT64,
	TYPE_UUID
} from './internal/type-code.js';
import { encodeUtf8 } from './internal/utf8.js';
import { encodeVLQ } from './internal/vlq.js';
import type { RawValue } from './raw.js';

const schemaBrand: unique symbol = Symbol('sef.schema');
const mapKeyBrand: unique symbol = Symbol('sef.map-key');
const optionInputBrand: unique symbol = Symbol('sef.option-input');
const arrayInputBrand: unique symbol = Symbol('sef.array-input');
const fieldBrand: unique symbol = Symbol('sef.field');
const structKeyBrand: unique symbol = Symbol('sef.struct-key');
const integerKeyBrand: unique symbol = Symbol('sef.integer-key');

export interface Schema<T> {
	readonly [schemaBrand]: T;
}

export interface MapKeySchema<T> extends Schema<T> {
	readonly [mapKeyBrand]: true;
}

export interface FieldSchema<T> {
	readonly [fieldBrand]: T;
}

export interface StructKey {
	readonly [structKeyBrand]: true;
}

type OptionInputSchema<T> = Schema<T> & { readonly [optionInputBrand]: true };
type ArrayInputSchema<T> = Schema<T> & { readonly [arrayInputBrand]: true };
type ComposableSchema<T> = Schema<T> & {
	readonly [optionInputBrand]: true;
	readonly [arrayInputBrand]: true;
};
type ShapeEntry = Schema<unknown> | FieldSchema<unknown>;
type StructShape = Readonly<Record<string, ShapeEntry>>;

export type Infer<S extends Schema<unknown>> = S extends Schema<infer T> ? T : never;
export type InferShape<Shape extends StructShape> = {
	-readonly [Key in keyof Shape]: Shape[Key] extends Schema<infer T> | FieldSchema<infer T>
		? T
		: never;
};

export type OptionSchema<T> = Schema<T | null> & { readonly [arrayInputBrand]: true };
export type ArraySchema<T> = ComposableSchema<T[]>;
export type MapSchema<K, V> = ComposableSchema<Map<K, V>>;
export type StructSchema<Shape extends StructShape> = ComposableSchema<InferShape<Shape>>;
export type UnionSchema<V extends Readonly<Record<string, Schema<unknown>>>> = ComposableSchema<
	{ [K in keyof V]: { variant: K; value: Infer<V[K]> } }[keyof V]
>;

interface IntegerNumberSchema extends MapKeySchema<number> {
	readonly [integerKeyBrand]: 'number';
}

interface IntegerBigintSchema extends MapKeySchema<bigint> {
	readonly [integerKeyBrand]: 'bigint';
}

const fieldMeta = new WeakMap<
	object,
	{ readonly schema: Schema<unknown>; readonly wireKey: string | StructKey }
>();
const structKeyMeta = new WeakMap<
	object,
	{ readonly encodedKey: Uint8Array; readonly display: string }
>();

function token<T>(): Schema<T> {
	return Object.freeze({}) as Schema<T>;
}

function scalar<T>(kind: ScalarKind, typeByte: number, mapKey: boolean): Schema<T> {
	const schema = token<T>();
	registerSchema(schema, { kind, descriptor: Uint8Array.of(typeByte), mapKey });
	return schema;
}

function composableScalar<T>(
	kind: ScalarKind,
	typeByte: number,
	mapKey: boolean
): ComposableSchema<T> {
	return scalar<T>(kind, typeByte, mapKey) as ComposableSchema<T>;
}

function mapKeyScalar<T>(
	kind: ScalarKind,
	typeByte: number
): MapKeySchema<T> & ComposableSchema<T> {
	return scalar<T>(kind, typeByte, true) as MapKeySchema<T> & ComposableSchema<T>;
}

export const bool = mapKeyScalar<boolean>('bool', TYPE_BOOL);
export const uint8 = scalar<number>('uint8', TYPE_UINT8, true) as IntegerNumberSchema &
	OptionInputSchema<number>;
export const uint16 = mapKeyScalar<number>('uint16', TYPE_UINT16) as IntegerNumberSchema &
	ComposableSchema<number>;
export const uint32 = mapKeyScalar<number>('uint32', TYPE_UINT32) as IntegerNumberSchema &
	ComposableSchema<number>;
export const uint64 = mapKeyScalar<bigint>('uint64', TYPE_UINT64) as IntegerBigintSchema &
	ComposableSchema<bigint>;
export const int8 = mapKeyScalar<number>('int8', TYPE_INT8) as IntegerNumberSchema &
	ComposableSchema<number>;
export const int16 = mapKeyScalar<number>('int16', TYPE_INT16) as IntegerNumberSchema &
	ComposableSchema<number>;
export const int32 = mapKeyScalar<number>('int32', TYPE_INT32) as IntegerNumberSchema &
	ComposableSchema<number>;
export const int64 = mapKeyScalar<bigint>('int64', TYPE_INT64) as IntegerBigintSchema &
	ComposableSchema<bigint>;
export const float32 = composableScalar<number>('float32', TYPE_FLOAT32, false);
export const float64 = composableScalar<number>('float64', TYPE_FLOAT64, false);
export const bytes = mapKeyScalar<Uint8Array>('bytes', TYPE_BYTES);
export const string = mapKeyScalar<string>('string', TYPE_STRING);
export const timestamp = composableScalar<Time>('timestamp', TYPE_TIMESTAMP, false);
export const duration = composableScalar<Duration>('duration', TYPE_DURATION, false);
export const uuid = composableScalar<UUID>('uuid', TYPE_UUID, false);
export const any = scalar<RawValue>('any', TYPE_ANY, false) as ArrayInputSchema<RawValue>;
export const raw = (() => {
	const schema = token<RawValue>();
	registerSchema(schema, { kind: 'raw' });
	return schema;
})();

export function option<T>(inner: OptionInputSchema<T>): OptionSchema<T> {
	const meta = metaFor(inner);
	if (meta.kind === 'option' || meta.kind === 'any' || meta.kind === 'raw') {
		throw new EncodeError(`option(${meta.kind}) is not supported`);
	}
	const schema = token<T | null>() as OptionSchema<T>;
	registerSchema(schema, { kind: 'option', child: inner });
	if (meta.kind !== 'lazy') {
		descriptorForSchema(schema);
	}
	return schema;
}

export function array<T>(element: ArrayInputSchema<T>): ArraySchema<T> {
	const meta = metaFor(element);
	if (meta.kind === 'uint8' || meta.kind === 'raw') {
		throw new EncodeError(
			meta.kind === 'uint8'
				? 'array(uint8) is invalid; use bytes'
				: 'raw has no static array element descriptor; use any'
		);
	}
	const schema = token<T[]>() as ArraySchema<T>;
	registerSchema(schema, { kind: 'array', child: element });
	if (meta.kind !== 'lazy') {
		descriptorForSchema(schema);
	}
	return schema;
}

export function union<const V extends Readonly<Record<string, Schema<unknown>>>>(
	variants: V
): UnionSchema<V> {
	const entries = Object.entries(variants);
	if (entries.length === 0) {
		throw new EncodeError('union must have at least one variant');
	}
	const internalVariants = new Map<string, { schema: Schema<unknown>; encodedName: Uint8Array }>();
	for (const [name, schema] of entries) {
		const meta = metaFor(schema);
		if (name.length === 0) {
			throw new EncodeError('union variant name must not be empty');
		}
		if (meta.kind === 'any') {
			throw new EncodeError('union variant schema any is descriptor-only; use raw');
		}
		const nameBytes = encodeUtf8(name);
		if (nameBytes.length > 0xffff_ffff) {
			throw new EncodeError(`union variant name ${JSON.stringify(name)} is too long`);
		}
		const length = encodeVLQ(nameBytes.length);
		const encodedName = new Uint8Array(length.length + nameBytes.length);
		encodedName.set(length);
		encodedName.set(nameBytes, length.length);
		internalVariants.set(name, { schema, encodedName });
	}
	const schema = token<Infer<UnionSchema<V>>>() as UnionSchema<V>;
	registerSchema(schema, { kind: 'union', variants: internalVariants });
	return schema;
}

export function map<K, V>(keySchema: MapKeySchema<K>, value: Schema<V>): MapSchema<K, V> {
	const keyMeta = metaFor(keySchema);
	const valueKind = metaFor(value).kind;
	if (
		keyMeta.kind === 'raw' ||
		keyMeta.kind === 'option' ||
		keyMeta.kind === 'array' ||
		keyMeta.kind === 'map' ||
		keyMeta.kind === 'struct' ||
		keyMeta.kind === 'union' ||
		keyMeta.kind === 'lazy' ||
		!keyMeta.mapKey
	) {
		throw new EncodeError(`type ${keyMeta.kind} is not a valid map key`);
	}
	if (valueKind === 'any') {
		throw new EncodeError('map value schema any is descriptor-only; use raw');
	}
	const schema = token<Map<K, V>>() as MapSchema<K, V>;
	registerSchema(schema, { kind: 'map', key: keySchema, value });
	return schema;
}

export function lazy<T>(factory: () => Schema<T>): ComposableSchema<T> {
	if (typeof factory !== 'function') {
		throw new TypeError('lazy factory must be a function');
	}
	const schema = token<T>() as ComposableSchema<T>;
	registerSchema(schema, {
		kind: 'lazy',
		factory,
		resolving: false
	});
	return schema;
}

export function key(schema: IntegerNumberSchema, value: number): StructKey;
export function key(schema: IntegerBigintSchema, value: bigint): StructKey;
export function key(schema: MapKeySchema<unknown>, value: number | bigint): StructKey {
	const meta = metaFor(schema);
	if (
		meta.kind === 'raw' ||
		meta.kind === 'option' ||
		meta.kind === 'array' ||
		meta.kind === 'map' ||
		meta.kind === 'struct' ||
		meta.kind === 'union' ||
		meta.kind === 'lazy' ||
		!integerKinds.has(meta.kind)
	) {
		throw new EncodeError(`type ${meta.kind} is not a valid integer struct key`);
	}
	const descriptor = descriptorForSchema(schema);
	if (descriptor === undefined) {
		throw new EncodeError(`schema ${meta.kind} has no static descriptor`);
	}
	const width = integerWidths[meta.kind as IntegerKind];
	const encodedKey = new Uint8Array(1 + width);
	encodedKey[0] = descriptor[0] as number;
	const view = new DataView(encodedKey.buffer);
	writeIntegerKey(view, meta.kind as IntegerKind, value);
	const structKey = Object.freeze({}) as StructKey;
	structKeyMeta.set(structKey, { encodedKey, display: `${meta.kind}(${String(value)})` });
	return structKey;
}

export function field<T>(schema: Schema<T>, wireKey: string | StructKey): FieldSchema<T> {
	metaFor(schema);
	if (typeof wireKey !== 'string' && !structKeyMeta.has(wireKey)) {
		throw new TypeError('expected a string or SEF struct key');
	}
	const fieldSchema = Object.freeze({}) as FieldSchema<T>;
	fieldMeta.set(fieldSchema, { schema, wireKey });
	return fieldSchema;
}

export function struct<const Shape extends StructShape>(shape: Shape): StructSchema<Shape> {
	const fields = Object.entries(shape).map(([name, entry]) => createInternalField(name, entry));
	fields.sort((left, right) => compareEncodedBytes(left.encodedKey, right.encodedKey));
	for (let index = 1; index < fields.length; index++) {
		if (compareEncodedBytes(fields[index - 1]!.encodedKey, fields[index]!.encodedKey) === 0) {
			throw new EncodeError(`duplicate struct key ${fields[index]!.display}`);
		}
	}
	const schema = token<InferShape<Shape>>() as StructSchema<Shape>;
	registerSchema(schema, { kind: 'struct', fields: Object.freeze(fields) });
	return schema;
}

export function isSchema(value: unknown): value is Schema<unknown> {
	return tryMetaFor(value) !== undefined;
}

function createInternalField(name: string, entry: ShapeEntry): InternalField {
	const wrapped = fieldMeta.get(entry);
	const schema = wrapped?.schema ?? (entry as Schema<unknown>);
	if (metaFor(schema).kind === 'any') {
		throw new EncodeError(
			`struct field ${JSON.stringify(name)} schema any is descriptor-only; use raw`
		);
	}
	const wireKey = wrapped?.wireKey ?? name;
	if (typeof wireKey !== 'string') {
		const meta = structKeyMeta.get(wireKey);
		if (meta === undefined) {
			throw new TypeError('expected a SEF struct key');
		}
		return { name, schema, encodedKey: meta.encodedKey, display: `${name} (${meta.display})` };
	}
	const keyBytes = encodeUtf8(wireKey);
	if (keyBytes.length > 0xffff_ffff) {
		throw new EncodeError(`struct field name ${JSON.stringify(wireKey)} is too long`);
	}
	return {
		name,
		schema,
		encodedKey: encodeStringKey(keyBytes),
		display: wireKey === name ? name : `${name} (${JSON.stringify(wireKey)})`
	};
}

function encodeStringKey(bytes: Uint8Array): Uint8Array {
	const length = encodeVLQ(bytes.length);
	const encoded = new Uint8Array(1 + length.length + bytes.length);
	encoded[0] = TYPE_STRING;
	encoded.set(length, 1);
	encoded.set(bytes, 1 + length.length);
	return encoded;
}

type IntegerKind = 'uint8' | 'uint16' | 'uint32' | 'uint64' | 'int8' | 'int16' | 'int32' | 'int64';
const integerKinds = new Set<ScalarKind>([
	'uint8',
	'uint16',
	'uint32',
	'uint64',
	'int8',
	'int16',
	'int32',
	'int64'
]);
const integerWidths: Record<IntegerKind, number> = {
	uint8: 1,
	uint16: 2,
	uint32: 4,
	uint64: 8,
	int8: 1,
	int16: 2,
	int32: 4,
	int64: 8
};

function writeIntegerKey(view: DataView, kind: IntegerKind, value: number | bigint): void {
	switch (kind) {
		case 'uint8':
			assertNumberKey(value, 0, 0xff);
			view.setUint8(1, value);
			return;
		case 'uint16':
			assertNumberKey(value, 0, 0xffff);
			view.setUint16(1, value, true);
			return;
		case 'uint32':
			assertNumberKey(value, 0, 0xffff_ffff);
			view.setUint32(1, value, true);
			return;
		case 'int8':
			assertNumberKey(value, -0x80, 0x7f);
			view.setInt8(1, value);
			return;
		case 'int16':
			assertNumberKey(value, -0x8000, 0x7fff);
			view.setInt16(1, value, true);
			return;
		case 'int32':
			assertNumberKey(value, -0x8000_0000, 0x7fff_ffff);
			view.setInt32(1, value, true);
			return;
		case 'uint64':
			assertBigintKey(value, 0n, (1n << 64n) - 1n);
			view.setBigUint64(1, value, true);
			return;
		case 'int64':
			assertBigintKey(value, -(1n << 63n), (1n << 63n) - 1n);
			view.setBigInt64(1, value, true);
	}
}

function assertNumberKey(
	value: number | bigint,
	minimum: number,
	maximum: number
): asserts value is number {
	if (typeof value !== 'number' || !Number.isInteger(value) || value < minimum || value > maximum) {
		throw new EncodeError(`integer must be from ${minimum} through ${maximum}`);
	}
}

function assertBigintKey(
	value: number | bigint,
	minimum: bigint,
	maximum: bigint
): asserts value is bigint {
	if (typeof value !== 'bigint' || value < minimum || value > maximum) {
		throw new EncodeError(`integer must be a bigint from ${minimum} through ${maximum}`);
	}
}

export { resolveLazySchema };
