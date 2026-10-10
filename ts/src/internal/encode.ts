import { Time } from '@neko-sc/time';
import { UUID } from '@neko-sc/uuid';
import { EncodeError } from '../errors.js';
import { RawValue, rawValueContents } from '../raw.js';
import type { Schema } from '../schema.js';
import { compareEncodedBytes } from './map.js';
import { descriptorForSchema, metaFor, resolveLazySchema } from './schema-meta.js';
import { TYPE_STRING, TYPE_UINT32 } from './type-code.js';
import { acquireWriter, encodeStringPayload, releaseWriter, Writer } from './writer.js';

const MIN_INT64 = -(1n << 63n);
const MAX_INT64 = (1n << 63n) - 1n;
const MAX_UINT64 = (1n << 64n) - 1n;
const CANONICAL_NAN_FLOAT32 = 0x7fc0_0000;
const CANONICAL_NAN_FLOAT64 = 0x7ff8_0000_0000_0000n;
const NATIVE_LITTLE_ENDIAN = new Uint8Array(new Uint16Array([1]).buffer)[0] === 1;

interface EncodeState {
	writer: Writer | undefined;
	readonly path: (string | number)[];
	readonly active: WeakSet<object>;
	depth: number;
	maxDepth: number;
}

type ActiveEncodeState = EncodeState & { writer: Writer };
type PayloadWriter = (state: ActiveEncodeState, value: unknown) => void;
const hasOwn = Object.hasOwn;

type StructWriterFactory = (
	plans: readonly PayloadWriter[],
	prefixes: readonly Uint8Array[],
	fieldNames: readonly string[],
	hasOwn: (object: object, property: PropertyKey) => boolean,
	enterContainer: (state: ActiveEncodeState, value: object) => void,
	leaveContainer: (state: ActiveEncodeState, value: object) => void,
	fail: (state: ActiveEncodeState, message: string) => never
) => PayloadWriter;

interface CompiledStructField {
	readonly name: string;
	readonly prefix: Uint8Array;
	readonly payload: PayloadWriter;
}

interface EncodedMapEntry {
	readonly key: Uint8Array;
	readonly value: Uint8Array;
}

const payloadWriterCache = new WeakMap<Schema<unknown>, PayloadWriter>();
const valueWriterCache = new WeakMap<Schema<unknown>, PayloadWriter>();
const statePool: EncodeState[] = [];
const MAX_POOLED_STATES = 8;
let structCodegenUnavailable = false;
let forceStructCodegenFallback = false;

export function setStructCodegenFallbackForTest(forceFallback: boolean): void {
	forceStructCodegenFallback = forceFallback;
}

export function encodeWithSchema<T>(schema: Schema<T>, value: T, maxDepth: number): Uint8Array {
	const writer = acquireWriter();
	const state = statePool.pop() ?? {
		writer: undefined,
		path: [],
		active: new WeakSet<object>(),
		depth: 0,
		maxDepth
	};
	state.writer = writer;
	state.maxDepth = maxDepth;
	try {
		writeValue(state as ActiveEncodeState, schema, value);
	} catch (error) {
		// A failed encode may leave path/depth/active dirty; drop the state instead of pooling it.
		releaseWriter(writer);
		throw error;
	}
	const result = writer.finish();
	releaseWriter(writer);
	state.path.length = 0;
	state.depth = 0;
	state.writer = undefined;
	if (statePool.length < MAX_POOLED_STATES) {
		statePool.push(state);
	}
	return result;
}

export function writeValue<T>(state: ActiveEncodeState, schema: Schema<T>, value: T): void {
	getValueWriter(schema)(state, value);
}

function getValueWriter(schema: Schema<unknown>): PayloadWriter {
	const cached = valueWriterCache.get(schema);
	if (cached !== undefined) {
		return cached;
	}
	const meta = metaFor(schema);
	if (meta.kind === 'lazy') {
		let target: PayloadWriter | undefined;
		const forwarding: PayloadWriter = (state, value) => {
			(target ??= getValueWriter(resolveLazySchema(schema)))(state, value);
		};
		valueWriterCache.set(schema, forwarding);
		target = getValueWriter(resolveLazySchema(schema));
		return forwarding;
	}
	let writer: PayloadWriter;
	if (meta.kind === 'raw') {
		writer = writeRaw;
	} else if (meta.kind === 'any') {
		writer = (state) => fail(state, 'any is descriptor-only; use raw for a dynamic value');
	} else {
		const descriptor = descriptorForSchema(schema);
		if (descriptor === undefined) {
			writer = (state) => fail(state, `schema ${meta.kind} has no value descriptor`);
		} else {
			const payload = getPayloadWriter(schema);
			const descriptorDepth = descriptor.length - 1;
			const writeDescribed: PayloadWriter = (state, value) => {
				state.writer.bytes(descriptor);
				payload(state, value);
			};
			// Limits are at least 1, so heads one level deep never need the check.
			writer =
				descriptorDepth <= 1
					? writeDescribed
					: (state, value) => {
							checkDescriptorDepth(state, descriptorDepth);
							writeDescribed(state, value);
						};
		}
	}
	valueWriterCache.set(schema, writer);
	return writer;
}

function getPayloadWriter(schema: Schema<unknown>): PayloadWriter {
	const cached = payloadWriterCache.get(schema);
	if (cached !== undefined) {
		return cached;
	}
	const meta = metaFor(schema);
	if (meta.kind === 'lazy') {
		let target: PayloadWriter | undefined;
		const forwarding: PayloadWriter = (state, value) => {
			(target ??= getPayloadWriter(resolveLazySchema(schema)))(state, value);
		};
		payloadWriterCache.set(schema, forwarding);
		target = getPayloadWriter(resolveLazySchema(schema));
		return forwarding;
	}
	let writer: PayloadWriter;
	switch (meta.kind) {
		case 'bool':
			writer = (state, value) => {
				if (typeof value !== 'boolean') {
					fail(state, 'bool value must be a boolean');
				}
				state.writer.u8(value ? 1 : 0);
			};
			break;
		case 'uint8':
			writer = (state, value) => {
				if (typeof value !== 'number' || !Number.isInteger(value) || value < 0 || value > 0xff) {
					fail(state, 'integer must be from 0 through 255');
				}
				state.writer.u8(value);
			};
			break;
		case 'uint16':
			writer = (state, value) => {
				if (typeof value !== 'number' || !Number.isInteger(value) || value < 0 || value > 0xffff) {
					fail(state, 'integer must be from 0 through 65535');
				}
				state.writer.u16le(value);
			};
			break;
		case 'uint32':
			writer = (state, value) => {
				if (
					typeof value !== 'number' ||
					!Number.isInteger(value) ||
					value < 0 ||
					value > 0xffff_ffff
				) {
					fail(state, 'integer must be from 0 through 4294967295');
				}
				state.writer.u32le(value);
			};
			break;
		case 'uint64':
			writer = (state, value) => {
				if (typeof value !== 'bigint' || value < 0n || value > MAX_UINT64) {
					fail(state, `integer must be a bigint from 0 through ${MAX_UINT64}`);
				}
				state.writer.u64le(value);
			};
			break;
		case 'int8':
			writer = (state, value) => {
				if (
					typeof value !== 'number' ||
					!Number.isInteger(value) ||
					value < -0x80 ||
					value > 0x7f
				) {
					fail(state, 'integer must be from -128 through 127');
				}
				state.writer.i8(value);
			};
			break;
		case 'int16':
			writer = (state, value) => {
				if (
					typeof value !== 'number' ||
					!Number.isInteger(value) ||
					value < -0x8000 ||
					value > 0x7fff
				) {
					fail(state, 'integer must be from -32768 through 32767');
				}
				state.writer.i16le(value);
			};
			break;
		case 'int32':
			writer = (state, value) => {
				if (
					typeof value !== 'number' ||
					!Number.isInteger(value) ||
					value < -0x8000_0000 ||
					value > 0x7fff_ffff
				) {
					fail(state, 'integer must be from -2147483648 through 2147483647');
				}
				state.writer.i32le(value);
			};
			break;
		case 'int64':
		case 'duration':
			writer = (state, value) => {
				if (typeof value !== 'bigint' || value < MIN_INT64 || value > MAX_INT64) {
					fail(state, `integer must be a bigint from ${MIN_INT64} through ${MAX_INT64}`);
				}
				state.writer.i64le(value);
			};
			break;
		case 'float32':
			writer = writeFloat32;
			break;
		case 'float64':
			writer = writeFloat64;
			break;
		case 'bytes':
			writer = (state, value) => {
				if (!(value instanceof Uint8Array)) {
					fail(state, 'bytes value must be a Uint8Array');
				}
				state.writer.vlq(value.length);
				state.writer.bytes(value);
			};
			break;
		case 'string':
			writer = writeString;
			break;
		case 'timestamp':
			writer = (state, value) => {
				if (!(value instanceof Time)) {
					fail(state, 'timestamp value must be a Time');
				}
				const seconds = value.unix();
				if (seconds < MIN_INT64 || seconds > MAX_INT64) {
					fail(state, `timestamp seconds must be from ${MIN_INT64} through ${MAX_INT64}`);
				}
				state.writer.i64le(seconds);
				state.writer.u32le(value.nanosecond());
			};
			break;
		case 'uuid':
			writer = (state, value) => {
				if (!(value instanceof UUID)) {
					fail(state, 'uuid value must be a UUID');
				}
				state.writer.bytes(value.bytes);
			};
			break;
		case 'any':
		case 'raw':
			writer = writeRaw;
			break;
		case 'option': {
			const inner = getPayloadWriter(meta.child);
			writer = (state, value) => {
				enterDepth(state);
				if (value === null) {
					state.writer.u8(0);
				} else {
					state.writer.u8(1);
					inner(state, value);
				}
				state.depth--;
			};
			break;
		}
		case 'array': {
			let elementKind: ReturnType<typeof metaFor>['kind'] | undefined;
			let elementWriter: PayloadWriter | undefined;
			writer = (state, value) => {
				elementKind ??= metaFor(resolveLazySchema(meta.child)).kind;
				elementWriter ??= getPayloadWriter(meta.child);
				writeArray(state, elementKind, elementWriter, value);
			};
			break;
		}
		case 'map': {
			let keyKind: ReturnType<typeof metaFor>['kind'] | undefined;
			let valueKind: ReturnType<typeof metaFor>['kind'] | undefined;
			let keyWriter: PayloadWriter | undefined;
			let mapValueWriter: PayloadWriter | undefined;
			writer = (state, value) => {
				keyKind ??= metaFor(resolveLazySchema(meta.key)).kind;
				valueKind ??= metaFor(resolveLazySchema(meta.value)).kind;
				keyWriter ??= getValueWriter(meta.key);
				mapValueWriter ??= getValueWriter(meta.value);
				writeMap(state, keyKind, valueKind, keyWriter, mapValueWriter, value);
			};
			break;
		}
		case 'struct': {
			// Compiled on first use, like arrays and maps, so nested structs compile
			// one level per value level and a deep schema meets the depth limit
			// instead of overflowing the stack.
			let compiled: PayloadWriter | undefined;
			writer = (state, value) => {
				(compiled ??= compileStructWriter(schema))(state, value);
			};
			break;
		}
		case 'union':
			writer = (state, value) => writeUnion(state, schema, value);
			break;
	}
	payloadWriterCache.set(schema, writer);
	return writer;
}

function writeString(state: ActiveEncodeState, value: unknown): void {
	if (typeof value !== 'string') {
		fail(state, 'string value must be a string');
	}
	try {
		state.writer.string(value);
	} catch (error) {
		if (error instanceof EncodeError) {
			fail(state, error.message.replace(/^sef: cannot encode: /, ''));
		}
		throw error;
	}
}

function compileStructWriter(schema: Schema<unknown>): PayloadWriter {
	const meta = metaFor(schema);
	if (meta.kind !== 'struct') {
		throw new TypeError('expected a struct schema');
	}
	// Every field is always written, so checking the deepest field head once
	// per struct matches the decoder's per-field check.
	let descriptorDepth = 0;
	const fields: CompiledStructField[] = meta.fields.map((field) => {
		const descriptor = descriptorForSchema(field.schema);
		descriptorDepth = Math.max(descriptorDepth, (descriptor?.length ?? 1) - 1);
		return {
			name: field.name,
			prefix:
				descriptor === undefined
					? field.encodedKey
					: concatenateBytes(field.encodedKey, descriptor),
			payload:
				metaFor(resolveLazySchema(field.schema)).kind === 'any'
					? (state) => fail(state, 'any is descriptor-only; use raw for a dynamic value')
					: getPayloadWriter(field.schema)
		};
	});
	const writer = compileStructFieldWriter(fields);
	// Limits are at least 1, so heads one level deep never need the check.
	if (descriptorDepth <= 1) {
		return writer;
	}
	return (state, value) => {
		checkDescriptorDepth(state, descriptorDepth);
		writer(state, value);
	};
}

function compileStructFieldWriter(fields: readonly CompiledStructField[]): PayloadWriter {
	if (forceStructCodegenFallback || structCodegenUnavailable) {
		return createStructWriterFallback(fields);
	}
	const declarations = fields
		.map(
			(_, index) =>
				`const p${index}=plans[${index}],b${index}=prefixes[${index}],n${index}=fieldNames[${index}];`
		)
		.join('');
	const statements = fields
		.map((field, index) => {
			const key = JSON.stringify(field.name);
			return `path[pathDepth]=n${index};const v${index}=value[${key}];if(v${index}===undefined||!hasOwn(value,${key})){fail(state,"required struct field is missing or undefined")}writer.bytes(b${index});p${index}(state,v${index});`;
		})
		.join('');
	try {
		// Schema field names are embedded with JSON.stringify; generated code only removes field-loop dispatch.
		// Encode state is discarded on failure, so the field path uses plain assignments with a single
		// truncation on success instead of per-field try/finally unwinding.
		// eslint-disable-next-line @typescript-eslint/no-implied-eval, @typescript-eslint/no-unsafe-call
		const factory = new Function(
			`return function(plans,prefixes,fieldNames,hasOwn,enterContainer,leaveContainer,fail){${declarations}return function(state,value){if(typeof value!=="object"||value===null||Array.isArray(value)){fail(state,"struct value must be an object")}enterContainer(state,value);const writer=state.writer;const path=state.path;const pathDepth=path.length;writer.vlq(${fields.length});${statements}path.length=pathDepth;leaveContainer(state,value)}}`
		)() as StructWriterFactory;
		return factory(
			fields.map((field) => field.payload),
			fields.map((field) => field.prefix),
			fields.map((field) => field.name),
			hasOwn,
			enterContainer,
			leaveContainer,
			fail
		);
	} catch {
		structCodegenUnavailable = true;
		return createStructWriterFallback(fields);
	}
}

function createStructWriterFallback(fields: readonly CompiledStructField[]): PayloadWriter {
	return (state, value) => {
		if (typeof value !== 'object' || value === null || Array.isArray(value)) {
			fail(state, 'struct value must be an object');
		}
		enterContainer(state, value);
		const pathDepth = state.path.length;
		state.writer.vlq(fields.length);
		for (const field of fields) {
			state.path[pathDepth] = field.name;
			const fieldValue = (value as Record<string, unknown>)[field.name];
			if (fieldValue === undefined || !hasOwn(value, field.name)) {
				fail(state, 'required struct field is missing or undefined');
			}
			state.writer.bytes(field.prefix);
			field.payload(state, fieldValue);
		}
		state.path.length = pathDepth;
		leaveContainer(state, value);
	};
}

function concatenateBytes(left: Uint8Array, right: Uint8Array): Uint8Array {
	const bytes = new Uint8Array(left.length + right.length);
	bytes.set(left);
	bytes.set(right, left.length);
	return bytes;
}

function writeUnion(state: ActiveEncodeState, schema: Schema<unknown>, value: unknown): void {
	const meta = metaFor(schema);
	if (meta.kind !== 'union') {
		throw new TypeError('expected a union schema');
	}
	if (typeof value !== 'object' || value === null || Array.isArray(value)) {
		fail(state, 'union value must be an object');
	}
	if (!hasOwn(value, 'variant')) {
		state.path.push('variant');
		try {
			fail(state, 'union variant is missing');
		} finally {
			state.path.pop();
		}
	}
	const variant = (value as Record<string, unknown>).variant;
	if (typeof variant !== 'string') {
		state.path.push('variant');
		try {
			fail(state, 'union variant must be a string');
		} finally {
			state.path.pop();
		}
	}
	const plan = meta.variants.get(variant);
	if (plan === undefined) {
		state.path.push('variant');
		try {
			fail(state, `unknown union variant ${JSON.stringify(variant)}`);
		} finally {
			state.path.pop();
		}
	}
	if (!hasOwn(value, 'value')) {
		state.path.push('value');
		try {
			fail(state, 'union value is missing');
		} finally {
			state.path.pop();
		}
	}
	withContainer(state, value, () => {
		state.writer.bytes(plan.encodedName);
		state.path.push('value');
		try {
			getValueWriter(plan.schema)(state, (value as Record<string, unknown>).value);
		} finally {
			state.path.pop();
		}
	});
}

function writeArray(
	state: ActiveEncodeState,
	elementKind: ReturnType<typeof metaFor>['kind'],
	elementWriter: PayloadWriter,
	value: unknown
): void {
	if (!Array.isArray(value)) {
		fail(state, 'array value must be an array');
	}
	withContainer(state, value, () => {
		if (value.length > 0xffff_ffff) {
			fail(state, 'array element count exceeds 2^32-1');
		}
		state.writer.vlq(value.length);
		if (NATIVE_LITTLE_ENDIAN && elementKind === 'float64') {
			const values = new Float64Array(value.length);
			for (let index = 0; index < value.length; index++) {
				const element: unknown = value[index];
				if (typeof element !== 'number') {
					state.path.push(index);
					try {
						fail(state, 'float64 value must be a number');
					} finally {
						state.path.pop();
					}
				}
				values[index] = Number.isNaN(element) ? Number.NaN : Object.is(element, -0) ? 0 : element;
			}
			state.writer.float64Array(values);
			return;
		}
		if (NATIVE_LITTLE_ENDIAN && elementKind === 'uint64') {
			const values = new BigUint64Array(value.length);
			for (let index = 0; index < value.length; index++) {
				const element: unknown = value[index];
				if (typeof element !== 'bigint' || element < 0n || element > MAX_UINT64) {
					state.path.push(index);
					try {
						fail(state, `integer must be a bigint from 0 through ${MAX_UINT64}`);
					} finally {
						state.path.pop();
					}
				}
				values[index] = element;
			}
			state.writer.uint64Array(values);
			return;
		}
		if (elementKind === 'string') {
			state.writer.reserve(value.length * 2);
			for (let index = 0; index < value.length; index++) {
				const element: unknown = value[index];
				if (typeof element !== 'string') {
					state.path.push(index);
					try {
						fail(state, 'string value must be a string');
					} finally {
						state.path.pop();
					}
				}
				try {
					state.writer.string(element);
				} catch (error) {
					if (error instanceof EncodeError) {
						state.path.push(index);
						try {
							fail(state, error.message.replace(/^sef: cannot encode: /, ''));
						} finally {
							state.path.pop();
						}
					}
					throw error;
				}
			}
			return;
		}
		for (let index = 0; index < value.length; index++) {
			state.path.push(index);
			try {
				elementWriter(state, value[index]);
			} finally {
				state.path.pop();
			}
		}
	});
}

function writeMap(
	state: ActiveEncodeState,
	keyKind: ReturnType<typeof metaFor>['kind'],
	valueKind: ReturnType<typeof metaFor>['kind'],
	keyValueWriter: PayloadWriter,
	mapValueWriter: PayloadWriter,
	value: unknown
): void {
	if (!(value instanceof Map)) {
		fail(state, 'map value must be a Map');
	}
	withContainer(state, value, () => {
		if (value.size > 0xffff_ffff) {
			fail(state, 'map element count exceeds 2^32-1');
		}
		if (keyKind === 'string') {
			const keys: string[] = [];
			const values: unknown[] = [];
			let asciiKeys = true;
			let presorted = true;
			for (const [key, mapValue] of value) {
				if (typeof key !== 'string') {
					fail(state, 'string value must be a string');
				}
				if (asciiKeys) {
					for (let index = 0; index < key.length; index++) {
						if (key.charCodeAt(index) >= 0x80) {
							asciiKeys = false;
							break;
						}
					}
				}
				if (
					presorted &&
					keys.length > 0 &&
					compareStringsByEncodedBytes(keys[keys.length - 1] as string, key) >= 0
				) {
					presorted = false;
				}
				keys.push(key);
				values.push(mapValue);
			}
			let order: number[] | undefined;
			let encodedKeys: Uint8Array[] | undefined;
			if (!presorted || !asciiKeys) {
				order = keys.map((_, index) => index);
				if (asciiKeys) {
					order.sort((left, right) =>
						compareStringsByEncodedBytes(keys[left] as string, keys[right] as string)
					);
				} else {
					// UTF-16 code-unit order diverges from encoded-byte order beyond ASCII.
					encodedKeys = keys.map((key) => encodeStringPayload(key));
					order.sort((left, right) =>
						compareEncodedBytes(encodedKeys![left] as Uint8Array, encodedKeys![right] as Uint8Array)
					);
				}
			}
			const writer = state.writer;
			writer.vlq(keys.length);
			if (valueKind === 'uint32') {
				for (let position = 0; position < keys.length; position++) {
					const index = order === undefined ? position : (order[position] as number);
					const entryValue = values[index];
					if (
						typeof entryValue !== 'number' ||
						!Number.isInteger(entryValue) ||
						entryValue < 0 ||
						entryValue > 0xffff_ffff
					) {
						fail(state, 'integer must be from 0 through 4294967295');
					}
					writer.u8(TYPE_STRING);
					writer.bytes(encodedKeys?.[index] ?? encodeStringPayload(keys[index] as string));
					writer.u8(TYPE_UINT32);
					writer.u32le(entryValue);
				}
				return;
			}
			if (valueKind === 'string') {
				for (let position = 0; position < keys.length; position++) {
					const index = order === undefined ? position : (order[position] as number);
					const entryValue = values[index];
					if (typeof entryValue !== 'string') {
						fail(state, 'string value must be a string');
					}
					writer.u8(TYPE_STRING);
					writer.bytes(encodedKeys?.[index] ?? encodeStringPayload(keys[index] as string));
					writer.u8(TYPE_STRING);
					writer.string(entryValue);
				}
				return;
			}
			for (let position = 0; position < keys.length; position++) {
				const index = order === undefined ? position : (order[position] as number);
				writer.u8(TYPE_STRING);
				writer.bytes(encodedKeys?.[index] ?? encodeStringPayload(keys[index] as string));
				mapValueWriter(state, values[index]);
			}
			return;
		}
		const entries: EncodedMapEntry[] = [];
		let index = 0;
		for (const [entryKey, entryValue] of value) {
			const keyWriter = acquireWriter();
			const valueWriter = acquireWriter();
			try {
				state.path.push(index);
				try {
					keyValueWriter({ ...state, writer: keyWriter }, entryKey);
					mapValueWriter({ ...state, writer: valueWriter }, entryValue);
				} finally {
					state.path.pop();
				}
				entries.push({ key: keyWriter.finish(), value: valueWriter.finish() });
			} finally {
				releaseWriter(keyWriter);
				releaseWriter(valueWriter);
			}
			index++;
		}
		entries.sort((left, right) => compareEncodedBytes(left.key, right.key));
		for (let entryIndex = 1; entryIndex < entries.length; entryIndex++) {
			if (compareEncodedBytes(entries[entryIndex - 1]!.key, entries[entryIndex]!.key) === 0) {
				fail(state, 'duplicate encoded map key');
			}
		}
		state.writer.vlq(entries.length);
		for (const entry of entries) {
			state.writer.bytes(entry.key);
			state.writer.bytes(entry.value);
		}
	});
}

function compareStringsByEncodedBytes(left: string, right: string): number {
	if (left.length !== right.length) {
		return left.length - right.length;
	}
	for (let index = 0; index < left.length; index++) {
		const difference = left.charCodeAt(index) - right.charCodeAt(index);
		if (difference !== 0) {
			return difference;
		}
	}
	return 0;
}

function writeFloat32(state: ActiveEncodeState, value: unknown): void {
	if (typeof value !== 'number') {
		fail(state, 'float32 value must be a number');
	}
	if (Number.isNaN(value)) {
		state.writer.u32le(CANONICAL_NAN_FLOAT32);
		return;
	}
	if (Number.isFinite(value) && Math.fround(value) !== value) {
		fail(state, 'float32 value is not exactly representable; use f32() for lossy narrowing');
	}
	state.writer.f32le(Object.is(value, -0) ? 0 : value);
}

function writeFloat64(state: ActiveEncodeState, value: unknown): void {
	if (typeof value !== 'number') {
		fail(state, 'float64 value must be a number');
	}
	if (Number.isNaN(value)) {
		state.writer.u64le(CANONICAL_NAN_FLOAT64);
		return;
	}
	state.writer.f64le(Object.is(value, -0) ? 0 : value);
}

function writeRaw(state: ActiveEncodeState, value: unknown): void {
	if (!(value instanceof RawValue)) {
		fail(state, 'raw value must be a RawValue');
	}
	// The embedded value counts from the depth where it is embedded (RFC 10.2.1).
	const { bytes, nesting } = rawValueContents(value);
	if (state.depth + nesting.depth > state.maxDepth) {
		fail(state, `nesting exceeds depth limit ${state.maxDepth}`);
	}
	checkDescriptorDepth(state, nesting.descriptorDepth);
	state.writer.bytes(bytes);
}

function withContainer(state: ActiveEncodeState, value: object, encode: () => void): void {
	enterContainer(state, value);
	try {
		encode();
	} finally {
		leaveContainer(state, value);
	}
}

function enterContainer(state: ActiveEncodeState, value: object): void {
	if (state.active.has(value)) {
		fail(state, 'circular reference');
	}
	enterDepth(state);
	state.active.add(value);
}

function enterDepth(state: ActiveEncodeState): void {
	state.depth++;
	if (state.depth > state.maxDepth) {
		state.depth--;
		fail(state, `nesting exceeds depth limit ${state.maxDepth}`);
	}
}

function checkDescriptorDepth(state: ActiveEncodeState, depth: number): void {
	if (depth > state.maxDepth) {
		fail(state, `descriptor nesting exceeds depth limit ${state.maxDepth}`);
	}
}

function leaveContainer(state: ActiveEncodeState, value: object): void {
	state.active.delete(value);
	state.depth--;
}

function fail(state: ActiveEncodeState, message: string): never {
	throw new EncodeError(message, state.path);
}
