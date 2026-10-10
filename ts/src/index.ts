import { DecodeError } from './errors.js';
import { decodeWithSchema, skipValue } from './internal/decode.js';
import { encodeWithSchema } from './internal/encode.js';
import { Reader } from './internal/reader.js';
import { resolveEncodeMaxDepth, type DecodeOptions, type EncodeOptions } from './options.js';
import type { Schema } from './schema.js';

export { DecodeError, EncodeError } from './errors.js';
export type { DecodeOptions, EncodeOptions } from './options.js';
export { RawValue } from './raw.js';
export { f32 } from './scalars.js';
export {
	any,
	array,
	bool,
	bytes,
	duration,
	float32,
	float64,
	field,
	int8,
	int16,
	int32,
	int64,
	key,
	lazy,
	map,
	option,
	raw,
	string,
	struct,
	timestamp,
	uint8,
	uint16,
	uint32,
	uint64,
	union,
	uuid
} from './schema.js';
export type { FieldSchema, Infer, MapKeySchema, Schema, StructKey, UnionSchema } from './schema.js';

export function validate(input: Uint8Array, options?: DecodeOptions): void {
	const reader = new Reader(input, options);
	ensureInput(reader);
	skipValue(reader);
	ensureConsumed(reader);
}

export function encode<T>(schema: Schema<T>, value: T, options?: EncodeOptions): Uint8Array {
	return encodeWithSchema(schema, value, resolveEncodeMaxDepth(options));
}

export function decode<T>(schema: Schema<T>, input: Uint8Array, options?: DecodeOptions): T {
	const reader = new Reader(input, options);
	ensureInput(reader);
	const value = decodeWithSchema(reader, schema);
	ensureConsumed(reader);
	return value;
}

function ensureInput(reader: Reader): void {
	if (reader.input.length === 0) {
		throw new DecodeError(0, 'empty input');
	}
}

function ensureConsumed(reader: Reader): void {
	if (reader.remaining() !== 0) {
		throw new DecodeError(reader.offset, `${reader.remaining()} trailing bytes after value`);
	}
}
