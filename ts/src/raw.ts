import { DecodeError } from './errors.js';
import { skipValue } from './internal/decode.js';
import { Reader } from './internal/reader.js';
import type { DecodeOptions } from './options.js';

const contents = new WeakMap<RawValue, RawContents>();

// Raw bytes were validated when the value was created, so measuring them again
// needs no limits.
const unlimited: DecodeOptions = {
	maxDepth: Number.MAX_SAFE_INTEGER,
	maxElements: Number.MAX_SAFE_INTEGER,
	maxTotalElements: Number.MAX_SAFE_INTEGER,
	maxByteLength: Number.MAX_SAFE_INTEGER
};

/** Value depth and deepest value head of a raw value, counted from its start (RFC 10.2.1). */
interface RawNesting {
	readonly depth: number;
	readonly descriptorDepth: number;
}

interface RawContents {
	readonly bytes: Uint8Array;
	nesting: RawNesting | undefined;
}

export class RawValue {
	constructor(bytes: Uint8Array, options: DecodeOptions = {}) {
		if (!(bytes instanceof Uint8Array)) {
			throw new TypeError('raw value bytes must be a Uint8Array');
		}
		const reader = new Reader(bytes, options);
		if (bytes.length === 0) {
			throw new DecodeError(0, 'empty input');
		}
		skipValue(reader);
		if (reader.remaining() !== 0) {
			throw new DecodeError(reader.offset, `${reader.remaining()} trailing bytes after value`);
		}
		contents.set(this, { bytes: new Uint8Array(bytes), nesting: reader.peak });
		Object.freeze(this);
	}

	get bytes(): Uint8Array {
		return (contents.get(this) as RawContents).bytes.slice();
	}

	equals(other: RawValue): boolean {
		const left = (contents.get(this) as RawContents).bytes;
		const right = contents.get(other)?.bytes;
		return (
			right !== undefined &&
			left.length === right.length &&
			left.every((byte, index) => byte === right[index])
		);
	}
}

export function rawValueFromValidated(bytes: Uint8Array): RawValue {
	const value = Object.create(RawValue.prototype) as RawValue;
	contents.set(value, { bytes: new Uint8Array(bytes), nesting: undefined });
	return Object.freeze(value);
}

/**
 * Bytes and nesting of a raw value. Decoded raw values were validated in place,
 * so their nesting is measured on first use instead of on every decode.
 */
export function rawValueContents(value: RawValue): { bytes: Uint8Array; nesting: RawNesting } {
	const entry = contents.get(value) as RawContents;
	if (entry.nesting === undefined) {
		const reader = new Reader(entry.bytes, unlimited);
		skipValue(reader);
		entry.nesting = reader.peak;
	}
	return entry as { bytes: Uint8Array; nesting: RawNesting };
}
