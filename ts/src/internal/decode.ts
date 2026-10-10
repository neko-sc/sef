import { Time } from '@neko-sc/time';
import { UUID } from '@neko-sc/uuid';
import { DecodeError } from '../errors.js';
import { RawValue, rawValueFromValidated } from '../raw.js';
import type { Schema } from '../schema.js';
import { parseDescriptor, type Desc } from './descriptor.js';
import { compareEncodedByteRanges, compareEncodedBytes } from './map.js';
import { Reader } from './reader.js';
import {
	descriptorForSchema,
	metaFor,
	resolveLazySchema,
	type InternalField
} from './schema-meta.js';
import {
	isValidMapKeyTypeByte,
	TYPE_ANY,
	TYPE_ARRAY,
	TYPE_BOOL,
	TYPE_BYTES,
	TYPE_DURATION,
	TYPE_FLOAT32,
	TYPE_FLOAT64,
	TYPE_INT8,
	TYPE_INT16,
	TYPE_INT32,
	TYPE_INT64,
	TYPE_MAP,
	TYPE_OPTION,
	TYPE_STRING,
	TYPE_TIMESTAMP,
	TYPE_UINT8,
	TYPE_UINT16,
	TYPE_UINT32,
	TYPE_UINT64,
	TYPE_UNION,
	TYPE_UUID
} from './type-code.js';
import { decodeUtf8Range, validateUtf8 } from './utf8.js';
import { decodeVLQ } from './vlq.js';

const NEGATIVE_ZERO_FLOAT32 = 0x8000_0000;
const CANONICAL_NAN_FLOAT32 = 0x7fc0_0000;
const EXPONENT_MASK_FLOAT32 = 0x7f80_0000;
const MANTISSA_MASK_FLOAT32 = 0x007f_ffff;

const NEGATIVE_ZERO_FLOAT64 = 0x8000_0000_0000_0000n;
const CANONICAL_NAN_FLOAT64 = 0x7ff8_0000_0000_0000n;
const EXPONENT_MASK_FLOAT64 = 0x7ff0_0000_0000_0000n;
const MANTISSA_MASK_FLOAT64 = 0x000f_ffff_ffff_ffffn;
const NATIVE_LITTLE_ENDIAN = new Uint8Array(new Uint16Array([1]).buffer)[0] === 1;

type PayloadReader = (reader: Reader) => unknown;
type ValueReader = (reader: Reader) => unknown;
type StructReader = (reader: Reader) => Record<string, unknown> | undefined;
type StructReaderFactory = (
	readers: readonly ValueReader[],
	prefixes: readonly Uint8Array[],
	consumeBytesIfEqual: (reader: Reader, expected: Uint8Array) => boolean
) => StructReader;

const payloadReaderCache = new WeakMap<Schema<unknown>, PayloadReader>();
const valueReaderCache = new WeakMap<Schema<unknown>, ValueReader>();
const structReaderCache = new WeakMap<Schema<unknown>, StructReader>();
let structCodegenUnavailable = false;
let forceStructCodegenFallback = false;

export function setStructCodegenFallbackForTest(forceFallback: boolean): void {
	forceStructCodegenFallback = forceFallback;
}

export function skipValue(reader: Reader): void {
	const descriptor = parseDescriptor(reader);
	if (descriptor.typeByte === TYPE_ANY) {
		throw new DecodeError(reader.offset, '0x02 (any) is not a value type byte');
	}
	skipPayload(reader, descriptor);
}

export function skipPayload(reader: Reader, descriptor: Desc): void {
	switch (descriptor.typeByte) {
		case TYPE_BOOL: {
			const payload = reader.u8();
			if (payload > 1) {
				throw new DecodeError(reader.offset, `invalid bool payload 0x${hex(payload)}`);
			}
			return;
		}
		case TYPE_ANY:
			skipValue(reader);
			return;
		case TYPE_OPTION: {
			reader.enterDepth();
			const presence = reader.u8();
			if (presence === 1) {
				skipPayload(reader, descriptor.inner);
			} else if (presence !== 0) {
				throw new DecodeError(reader.offset, `invalid option presence byte 0x${hex(presence)}`);
			}
			reader.leaveDepth();
			return;
		}
		case TYPE_UINT8:
		case TYPE_INT8:
			reader.skip(1);
			return;
		case TYPE_UINT16:
		case TYPE_INT16:
			reader.skip(2);
			return;
		case TYPE_UINT32:
		case TYPE_INT32:
			reader.skip(4);
			return;
		case TYPE_UINT64:
		case TYPE_INT64:
		case TYPE_DURATION:
			reader.skip(8);
			return;
		case TYPE_FLOAT32:
			readFloat32(reader);
			return;
		case TYPE_FLOAT64:
			readFloat64(reader);
			return;
		case TYPE_BYTES:
			reader.skip(readLength(reader, reader.limits.maxByteLength, 'byte length'));
			return;
		case TYPE_STRING: {
			const length = readLength(reader, reader.limits.maxByteLength, 'byte length');
			const offset = reader.offset;
			validateUtf8(reader.bytes(length), offset);
			return;
		}
		case TYPE_ARRAY: {
			const count = readContainerLength(reader);
			reader.enterDepth();
			try {
				for (let index = 0; index < count; index++) {
					skipPayload(reader, descriptor.inner);
				}
			} finally {
				reader.leaveDepth();
			}
			return;
		}
		case TYPE_MAP:
			skipMapPayload(reader);
			return;
		case TYPE_UNION:
			readUnionName(reader);
			reader.consumeContainerElements(1);
			reader.enterDepth();
			try {
				skipValue(reader);
			} finally {
				reader.leaveDepth();
			}
			return;
		case TYPE_TIMESTAMP:
			readTimestamp(reader);
			return;
		case TYPE_UUID:
			reader.skip(16);
			return;
	}
}

export function decodeWithSchema<T>(reader: Reader, schema: Schema<T>): T {
	return getValueReader(schema)(reader) as T;
}

function getValueReader(schema: Schema<unknown>): ValueReader {
	const cached = valueReaderCache.get(schema);
	if (cached !== undefined) {
		return cached;
	}
	const meta = metaFor(schema);
	if (meta.kind === 'lazy') {
		let target: ValueReader | undefined;
		const forwarding: ValueReader = (reader) =>
			(target ??= getValueReader(resolveLazySchema(schema)))(reader);
		valueReaderCache.set(schema, forwarding);
		target = getValueReader(resolveLazySchema(schema));
		return forwarding;
	}
	let valueReader: ValueReader;
	if (meta.kind === 'raw') {
		valueReader = readRawValue;
	} else if (meta.kind === 'any') {
		valueReader = (reader) => {
			throw new DecodeError(reader.offset, 'any is descriptor-only; use raw for a dynamic value');
		};
	} else {
		const descriptor = descriptorForSchema(schema);
		if (descriptor === undefined) {
			valueReader = (reader) => {
				throw new DecodeError(reader.offset, `schema ${meta.kind} has no value descriptor`);
			};
		} else {
			const payloadReader = getPayloadReader(schema);
			const descriptorDepth = descriptor.length - 1;
			const readDescribed: ValueReader = (reader) => {
				consumeExpectedDescriptor(reader, descriptor, meta.kind);
				return payloadReader(reader);
			};
			// Limits are at least 1, so heads one level deep never need the check.
			valueReader =
				descriptorDepth <= 1
					? readDescribed
					: (reader) => {
							reader.checkDescriptorDepth(descriptorDepth);
							return readDescribed(reader);
						};
		}
	}
	valueReaderCache.set(schema, valueReader);
	return valueReader;
}

function getPayloadReader(schema: Schema<unknown>): PayloadReader {
	const cached = payloadReaderCache.get(schema);
	if (cached !== undefined) {
		return cached;
	}
	const meta = metaFor(schema);
	if (meta.kind === 'lazy') {
		let target: PayloadReader | undefined;
		const forwarding: PayloadReader = (reader) =>
			(target ??= getPayloadReader(resolveLazySchema(schema)))(reader);
		payloadReaderCache.set(schema, forwarding);
		target = getPayloadReader(resolveLazySchema(schema));
		return forwarding;
	}
	let payloadReader: PayloadReader;
	switch (meta.kind) {
		case 'bool':
			payloadReader = (reader) => {
				const value = reader.u8();
				if (value > 1) {
					throw new DecodeError(reader.offset, `invalid bool payload 0x${hex(value)}`);
				}
				return value === 1;
			};
			break;
		case 'uint8':
			payloadReader = (reader) => reader.u8();
			break;
		case 'uint16':
			payloadReader = (reader) => reader.u16le();
			break;
		case 'uint32':
			payloadReader = (reader) => reader.u32le();
			break;
		case 'uint64':
			payloadReader = (reader) => reader.u64le();
			break;
		case 'int8':
			payloadReader = (reader) => reader.i8();
			break;
		case 'int16':
			payloadReader = (reader) => reader.i16le();
			break;
		case 'int32':
			payloadReader = (reader) => reader.i32le();
			break;
		case 'int64':
		case 'duration':
			payloadReader = (reader) => reader.i64le();
			break;
		case 'float32':
			payloadReader = readFloat32;
			break;
		case 'float64':
			payloadReader = readFloat64;
			break;
		case 'bytes':
			payloadReader = (reader) =>
				new Uint8Array(
					reader.bytes(readLength(reader, reader.limits.maxByteLength, 'byte length'))
				);
			break;
		case 'string':
			payloadReader = readString;
			break;
		case 'timestamp':
			payloadReader = (reader) => {
				const timestamp = readTimestamp(reader);
				return Time.unix(timestamp.seconds, timestamp.nanoseconds);
			};
			break;
		case 'uuid':
			payloadReader = (reader) => new UUID(reader.bytes(16));
			break;
		case 'any':
		case 'raw':
			payloadReader = readRawValue;
			break;
		case 'option': {
			const inner = getPayloadReader(meta.child);
			payloadReader = (reader) => {
				reader.enterDepth();
				const presence = reader.u8();
				if (presence !== 0 && presence !== 1) {
					throw new DecodeError(reader.offset, `invalid option presence byte 0x${hex(presence)}`);
				}
				const value = presence === 0 ? null : inner(reader);
				reader.leaveDepth();
				return value;
			};
			break;
		}
		case 'array': {
			let element: Schema<unknown> | undefined;
			let elementKind: ReturnType<typeof metaFor>['kind'] | undefined;
			let elementReader: PayloadReader | undefined;
			payloadReader = (reader) => {
				element ??= meta.child;
				elementKind ??= metaFor(resolveLazySchema(element)).kind;
				elementReader ??= getPayloadReader(element);
				return decodeArray(reader, elementKind, elementReader);
			};
			break;
		}
		case 'map': {
			let keyKind: ReturnType<typeof metaFor>['kind'] | undefined;
			let valueKind: ReturnType<typeof metaFor>['kind'] | undefined;
			let keyReader: ValueReader | undefined;
			let mapValueReader: ValueReader | undefined;
			payloadReader = (reader) => {
				keyKind ??= metaFor(resolveLazySchema(meta.key)).kind;
				valueKind ??= metaFor(resolveLazySchema(meta.value)).kind;
				keyReader ??= getValueReader(meta.key);
				mapValueReader ??= getValueReader(meta.value);
				return decodeMap(reader, keyKind, valueKind, keyReader, mapValueReader);
			};
			break;
		}
		case 'struct':
			payloadReader = (reader) => decodeStruct(reader, schema);
			break;
		case 'union':
			payloadReader = (reader) => decodeUnion(reader, schema);
			break;
	}
	payloadReaderCache.set(schema, payloadReader);
	return payloadReader;
}

function readString(reader: Reader): string {
	const length = readLength(reader, reader.limits.maxByteLength, 'byte length');
	const offset = reader.offset;
	reader.skip(length);
	return decodeUtf8Range(reader.input, offset, length);
}

export function readUnionName(reader: Reader): string {
	const length = readLength(reader, reader.limits.maxByteLength, 'union name byte length');
	if (length === 0) {
		throw new DecodeError(reader.offset, 'union variant name must not be empty');
	}
	const offset = reader.offset;
	reader.skip(length);
	return decodeUtf8Range(reader.input, offset, length);
}

export function decodePayload<T>(reader: Reader, schema: Schema<T>): T {
	return getPayloadReader(schema)(reader) as T;
}

export function readLength(reader: Reader, limit: number, description: string): number {
	const length = decodeVLQ(reader);
	if (length > limit) {
		throw new DecodeError(reader.offset, `${description} ${length} exceeds limit ${limit}`);
	}
	return length;
}

function readContainerLength(reader: Reader): number {
	const count = readLength(reader, reader.limits.maxElements, 'element count');
	reader.consumeContainerElements(count);
	return count;
}

function consumeExpectedDescriptor(reader: Reader, descriptor: Uint8Array, kind: string): void {
	const offset = reader.offset;
	if (descriptor.length > reader.remaining()) {
		reader.bytes(descriptor.length);
	}
	for (let index = 0; index < descriptor.length; index++) {
		if (reader.input[offset + index] !== descriptor[index]) {
			throw new DecodeError(offset, `descriptor does not match schema ${kind}`);
		}
	}
	reader.offset += descriptor.length;
}

function decodeArray(
	reader: Reader,
	elementKind: ReturnType<typeof metaFor>['kind'],
	elementReader: PayloadReader
): unknown[] {
	const count = readContainerLength(reader);
	const elementWidth = elementKind === 'float64' || elementKind === 'uint64' ? 8 : 1;
	if (count > Math.floor(reader.remaining() / elementWidth)) {
		throw new DecodeError(
			reader.offset,
			`truncated: element count ${count} exceeds remaining ${reader.remaining()} bytes`
		);
	}
	reader.enterDepth();
	try {
		if (NATIVE_LITTLE_ENDIAN && elementKind === 'float64') {
			return decodeFloat64Array(reader, count);
		}
		if (NATIVE_LITTLE_ENDIAN && elementKind === 'uint64') {
			return decodeUint64Array(reader, count);
		}
		if (elementKind === 'string') {
			return decodeStringArray(reader, count);
		}
		const values = new Array<unknown>(count);
		for (let index = 0; index < count; index++) {
			values[index] = elementReader(reader);
		}
		return values;
	} finally {
		reader.leaveDepth();
	}
}

function decodeStringArray(reader: Reader, count: number): string[] {
	const values = new Array<string>(count);
	for (let index = 0; index < count; index++) {
		values[index] = readString(reader);
	}
	return values;
}

function decodeFloat64Array(reader: Reader, count: number): number[] {
	const byteLength = count * 8;
	const start = reader.offset;
	const values = new Array<number>(count);
	for (let index = 0; index < count; index++) {
		const offset = start + index * 8;
		const bits = reader.view.getBigUint64(offset, true);
		if (bits === NEGATIVE_ZERO_FLOAT64) {
			throw new DecodeError(offset, 'negative zero float64 is not canonical');
		}
		if (
			(bits & EXPONENT_MASK_FLOAT64) === EXPONENT_MASK_FLOAT64 &&
			(bits & MANTISSA_MASK_FLOAT64) !== 0n &&
			bits !== CANONICAL_NAN_FLOAT64
		) {
			throw new DecodeError(offset, 'non-canonical float64 NaN bit pattern');
		}
		values[index] = reader.view.getFloat64(offset, true);
	}
	reader.skip(byteLength);
	return values;
}

function decodeUint64Array(reader: Reader, count: number): bigint[] {
	const byteLength = count * 8;
	const start = reader.offset;
	const values = new Array<bigint>(count);
	for (let index = 0; index < count; index++) {
		values[index] = reader.view.getBigUint64(start + index * 8, true);
	}
	reader.skip(byteLength);
	return values;
}

function decodeUnion(reader: Reader, schema: Schema<unknown>): { variant: string; value: unknown } {
	const meta = metaFor(schema);
	if (meta.kind !== 'union') {
		throw new TypeError('expected a union schema');
	}
	const nameOffset = reader.offset;
	const variant = readUnionName(reader);
	const plan = meta.variants.get(variant);
	if (plan === undefined) {
		throw new DecodeError(nameOffset, `unknown union variant ${JSON.stringify(variant)}`);
	}
	reader.consumeContainerElements(1);
	reader.enterDepth();
	try {
		return { variant, value: getValueReader(plan.schema)(reader) };
	} finally {
		reader.leaveDepth();
	}
}

function decodeMap(
	reader: Reader,
	keyKind: ReturnType<typeof metaFor>['kind'],
	valueKind: ReturnType<typeof metaFor>['kind'],
	keyReader: ValueReader,
	mapValueReader: ValueReader
): Map<unknown, unknown> {
	const count = readContainerLength(reader);
	if (count > Math.floor(reader.remaining() / 2)) {
		throw new DecodeError(
			reader.offset,
			`truncated: map element count ${count} exceeds remaining ${reader.remaining()} bytes`
		);
	}
	reader.enterDepth();
	try {
		if (keyKind === 'string' && valueKind === 'uint32') {
			return decodeStringUint32Map(reader, count);
		}
		if (keyKind === 'string' && valueKind === 'string') {
			return decodeStringStringMap(reader, count);
		}
		const values = new Map<unknown, unknown>();
		let previousKey: Uint8Array | undefined;
		for (let index = 0; index < count; index++) {
			const start = reader.offset;
			const key = keyReader(reader);
			const encodedKey = reader.slice(start, reader.offset);
			checkKeyOrder(reader, previousKey, encodedKey);
			previousKey = encodedKey;
			values.set(key, mapValueReader(reader));
		}
		return values;
	} finally {
		reader.leaveDepth();
	}
}

function decodeStringUint32Map(reader: Reader, count: number): Map<unknown, unknown> {
	const values = new Map<unknown, unknown>();
	let previousStart = -1;
	let previousEnd = -1;
	for (let index = 0; index < count; index++) {
		const keyStart = reader.offset;
		if (reader.u8() !== TYPE_STRING) {
			throw new DecodeError(keyStart, 'descriptor does not match schema string');
		}
		const length = readLength(reader, reader.limits.maxByteLength, 'byte length');
		const stringStart = reader.offset;
		reader.skip(length);
		checkInputKeyOrder(reader, previousStart, previousEnd, keyStart, reader.offset);
		previousStart = keyStart;
		previousEnd = reader.offset;
		const key = decodeUtf8Range(reader.input, stringStart, length);
		const valueOffset = reader.offset;
		if (reader.u8() !== TYPE_UINT32) {
			throw new DecodeError(valueOffset, 'descriptor does not match schema uint32');
		}
		values.set(key, reader.u32le());
	}
	return values;
}

function decodeStringStringMap(reader: Reader, count: number): Map<unknown, unknown> {
	const values = new Map<unknown, unknown>();
	let previousStart = -1;
	let previousEnd = -1;
	for (let index = 0; index < count; index++) {
		const keyStart = reader.offset;
		if (reader.u8() !== TYPE_STRING) {
			throw new DecodeError(keyStart, 'descriptor does not match schema string');
		}
		const keyLength = readLength(reader, reader.limits.maxByteLength, 'byte length');
		const stringStart = reader.offset;
		reader.skip(keyLength);
		checkInputKeyOrder(reader, previousStart, previousEnd, keyStart, reader.offset);
		previousStart = keyStart;
		previousEnd = reader.offset;
		const key = decodeUtf8Range(reader.input, stringStart, keyLength);
		const valueOffset = reader.offset;
		if (reader.u8() !== TYPE_STRING) {
			throw new DecodeError(valueOffset, 'descriptor does not match schema string');
		}
		const valueLength = readLength(reader, reader.limits.maxByteLength, 'byte length');
		const valueStart = reader.offset;
		reader.skip(valueLength);
		values.set(key, decodeUtf8Range(reader.input, valueStart, valueLength));
	}
	return values;
}

function decodeStruct(reader: Reader, schema: Schema<unknown>): Record<string, unknown> {
	const fields = structFields(schema);
	const count = readContainerLength(reader);
	reader.enterDepth();
	try {
		if (count === fields.length) {
			const start = reader.offset;
			const totalElements = reader.totalElements;
			const values = getStructReader(schema)(reader);
			if (values !== undefined) {
				return values;
			}
			reader.offset = start;
			reader.restoreTotalElements(totalElements);
		}
		return decodeEvolvedStruct(reader, schema, count);
	} finally {
		reader.leaveDepth();
	}
}

function getStructReader(schema: Schema<unknown>): StructReader {
	const cached = structReaderCache.get(schema);
	if (cached !== undefined) {
		return cached;
	}
	const fields = structFields(schema);
	const readers = fields.map((field) => getValueReader(field.schema));
	const prefixes = fields.map((field) => field.encodedKey);
	let structReader: StructReader;
	if (forceStructCodegenFallback || structCodegenUnavailable) {
		structReader = createStructReaderFallback(schema, readers, prefixes);
	} else {
		const declarations = fields
			.map((_, index) => `const r${index}=readers[${index}],p${index}=prefixes[${index}];`)
			.join('');
		const statements = fields
			.map(
				(_, index) =>
					`if(!consumeBytesIfEqual(reader,p${index}))return undefined;const v${index}=r${index}(reader);`
			)
			.join('');
		const objectLiteral = fields
			.map((field, index) => `[${JSON.stringify(field.name)}]:v${index}`)
			.join(',');
		try {
			// Computed object keys preserve __proto__ as an own data property.
			// eslint-disable-next-line @typescript-eslint/no-implied-eval, @typescript-eslint/no-unsafe-call
			const factory = new Function(
				`return function(readers,prefixes,consumeBytesIfEqual){${declarations}return function(reader){${statements}return{${objectLiteral}}}}`
			)() as StructReaderFactory;
			structReader = factory(readers, prefixes, consumeBytesIfEqual);
		} catch {
			structCodegenUnavailable = true;
			structReader = createStructReaderFallback(schema, readers, prefixes);
		}
	}
	structReaderCache.set(schema, structReader);
	return structReader;
}

function createStructReaderFallback(
	schema: Schema<unknown>,
	readers: readonly ValueReader[],
	prefixes: readonly Uint8Array[]
): StructReader {
	const fields = structFields(schema);
	return (reader) => {
		const values: Record<string, unknown> = {};
		for (let index = 0; index < readers.length; index++) {
			if (!consumeBytesIfEqual(reader, prefixes[index] as Uint8Array)) {
				return undefined;
			}
			setStructField(values, fields[index]!.name, (readers[index] as ValueReader)(reader));
		}
		return values;
	};
}

function consumeBytesIfEqual(reader: Reader, expected: Uint8Array): boolean {
	const offset = reader.offset;
	if (expected.length > reader.remaining()) {
		reader.bytes(expected.length);
	}
	for (let index = 0; index < expected.length; index++) {
		if (reader.input[offset + index] !== expected[index]) {
			return false;
		}
	}
	reader.offset += expected.length;
	return true;
}

function decodeEvolvedStruct(
	reader: Reader,
	schema: Schema<unknown>,
	count: number
): Record<string, unknown> {
	const fields = structFields(schema);
	const values: Record<string, unknown> = {};
	let fieldIndex = 0;
	let previousKey: Uint8Array | undefined;
	for (let index = 0; index < count; index++) {
		const keyStart = reader.offset;
		if (!isValidMapKeyTypeByte(reader.peekU8())) {
			throw new DecodeError(
				reader.offset,
				`type 0x${hex(reader.peekU8())} is not a valid map key type`
			);
		}
		skipValue(reader);
		const encodedKey = reader.slice(keyStart, reader.offset);
		checkKeyOrder(reader, previousKey, encodedKey);
		previousKey = encodedKey;

		while (
			fieldIndex < fields.length &&
			compareEncodedBytes(fields[fieldIndex]!.encodedKey, encodedKey) < 0
		) {
			throw new DecodeError(
				keyStart,
				`missing required struct field ${JSON.stringify(fields[fieldIndex]!.display)}`
			);
		}

		const field = fields[fieldIndex];
		const comparison = field === undefined ? 1 : compareEncodedBytes(encodedKey, field.encodedKey);
		if (comparison === 0 && field !== undefined) {
			setStructField(values, field.name, decodeWithSchema(reader, field.schema));
			fieldIndex++;
		} else {
			if (reader.limits.rejectUnknownKeys) {
				throw new DecodeError(keyStart, 'unknown struct key');
			}
			skipValue(reader);
		}
	}
	if (fieldIndex < fields.length) {
		throw new DecodeError(
			reader.offset,
			`missing required struct field ${JSON.stringify(fields[fieldIndex]!.display)}`
		);
	}
	return values;
}

function structFields(schema: Schema<unknown>): readonly InternalField[] {
	const meta = metaFor(schema);
	if (meta.kind !== 'struct') {
		throw new TypeError('expected a struct schema');
	}
	return meta.fields;
}

function setStructField(values: Record<string, unknown>, name: string, value: unknown): void {
	if (name === '__proto__') {
		Object.defineProperty(values, name, {
			value,
			enumerable: true,
			writable: true,
			configurable: true
		});
		return;
	}
	values[name] = value;
}

function readRawValue(reader: Reader): RawValue {
	const start = reader.offset;
	skipValue(reader);
	return rawValueFromValidated(reader.slice(start, reader.offset));
}

function readFloat32(reader: Reader): number {
	const offset = reader.offset;
	const bits = reader.u32le();
	if (bits === NEGATIVE_ZERO_FLOAT32) {
		throw new DecodeError(offset, 'negative zero float32 is not canonical');
	}
	if (
		(bits & EXPONENT_MASK_FLOAT32) === EXPONENT_MASK_FLOAT32 &&
		(bits & MANTISSA_MASK_FLOAT32) !== 0 &&
		bits !== CANONICAL_NAN_FLOAT32
	) {
		throw new DecodeError(offset, 'non-canonical float32 NaN bit pattern');
	}
	return reader.view.getFloat32(offset, true);
}

function readFloat64(reader: Reader): number {
	const offset = reader.offset;
	const bits = reader.u64le();
	if (bits === NEGATIVE_ZERO_FLOAT64) {
		throw new DecodeError(offset, 'negative zero float64 is not canonical');
	}
	if (
		(bits & EXPONENT_MASK_FLOAT64) === EXPONENT_MASK_FLOAT64 &&
		(bits & MANTISSA_MASK_FLOAT64) !== 0n &&
		bits !== CANONICAL_NAN_FLOAT64
	) {
		throw new DecodeError(offset, 'non-canonical float64 NaN bit pattern');
	}
	return reader.view.getFloat64(offset, true);
}

function readTimestamp(reader: Reader): {
	readonly seconds: bigint;
	readonly nanoseconds: number;
} {
	const seconds = reader.i64le();
	const offset = reader.offset;
	const nanoseconds = reader.u32le();
	if (nanoseconds > 999_999_999) {
		throw new DecodeError(offset, `timestamp nanoseconds ${nanoseconds} out of range 0-999999999`);
	}
	return { seconds, nanoseconds };
}

function skipMapPayload(reader: Reader): void {
	const count = readContainerLength(reader);
	reader.enterDepth();
	try {
		let previousKey: Uint8Array | undefined;
		for (let index = 0; index < count; index++) {
			const typeByte = reader.peekU8();
			if (!isValidMapKeyTypeByte(typeByte)) {
				throw new DecodeError(reader.offset, `type 0x${hex(typeByte)} is not a valid map key type`);
			}

			const start = reader.offset;
			skipValue(reader);
			const key = reader.slice(start, reader.offset);
			checkKeyOrder(reader, previousKey, key);
			previousKey = key;
			skipValue(reader);
		}
	} finally {
		reader.leaveDepth();
	}
}

function checkInputKeyOrder(
	reader: Reader,
	previousStart: number,
	previousEnd: number,
	keyStart: number,
	keyEnd: number
): void {
	if (previousStart < 0) {
		return;
	}
	const order = compareEncodedByteRanges(
		reader.input,
		previousStart,
		previousEnd,
		reader.input,
		keyStart,
		keyEnd
	);
	if (order === 0) {
		throw new DecodeError(reader.offset, 'duplicate map key');
	}
	if (order > 0) {
		throw new DecodeError(reader.offset, 'map keys out of canonical order');
	}
}

function checkKeyOrder(reader: Reader, previous: Uint8Array | undefined, key: Uint8Array): void {
	if (previous === undefined) {
		return;
	}
	const order = compareEncodedBytes(previous, key);
	if (order === 0) {
		throw new DecodeError(reader.offset, 'duplicate map key');
	}
	if (order > 0) {
		throw new DecodeError(reader.offset, 'map keys out of canonical order');
	}
}

function hex(value: number): string {
	return value.toString(16).toUpperCase().padStart(2, '0');
}
