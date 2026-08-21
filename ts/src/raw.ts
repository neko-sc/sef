import { DecodeError } from './errors.js';
import { skipValue } from './internal/decode.js';
import { Reader } from './internal/reader.js';
import type { DecodeOptions } from './options.js';

const rawBytes = new WeakMap<RawValue, Uint8Array>();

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
		rawBytes.set(this, bytes.slice());
		Object.freeze(this);
	}

	get bytes(): Uint8Array {
		return (rawBytes.get(this) as Uint8Array).slice();
	}

	equals(other: RawValue): boolean {
		const left = rawBytes.get(this) as Uint8Array;
		const right = rawBytes.get(other);
		return (
			right !== undefined &&
			left.length === right.length &&
			left.every((byte, index) => byte === right[index])
		);
	}
}

export function rawValueFromValidated(bytes: Uint8Array): RawValue {
	const value = Object.create(RawValue.prototype) as RawValue;
	rawBytes.set(value, bytes.slice());
	return Object.freeze(value);
}

export function rawValueBytes(value: RawValue): Uint8Array {
	return rawBytes.get(value) as Uint8Array;
}
