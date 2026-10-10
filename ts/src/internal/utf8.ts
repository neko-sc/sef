import { DecodeError, EncodeError } from '../errors.js';

const decoder = new TextDecoder('utf-8', { fatal: true, ignoreBOM: true });
const encoder = new TextEncoder();
const CACHE_SIZE = 4096;
const MAX_CACHED_LENGTH = 64;

interface StringCacheEntry {
	readonly bytes: Uint8Array;
	readonly value: string;
}

const stringCache = Array.from<StringCacheEntry | undefined>({ length: CACHE_SIZE });

export function decodeUtf8(bytes: Uint8Array, offset = 0): string {
	return decodeUtf8Range(bytes, 0, bytes.length, offset);
}

export function decodeUtf8Range(
	bytes: Uint8Array,
	start: number,
	length: number,
	offset = start
): string {
	if (length <= MAX_CACHED_LENGTH) {
		const cacheIndex =
			(Math.imul(
				Math.imul(
					Math.imul(length * 31 + (bytes[start] as number), 31) +
						(bytes[start + length - 3] as number),
					31
				) + (bytes[start + length - 2] as number),
				31
			) +
				(bytes[start + length - 1] as number)) &
			(CACHE_SIZE - 1);
		const cached = stringCache[cacheIndex];
		if (cached !== undefined && cached.bytes.length === length) {
			let equal = true;
			for (let index = 0; index < length; index++) {
				if (cached.bytes[index] !== bytes[start + index]) {
					equal = false;
					break;
				}
			}
			if (equal) {
				return cached.value;
			}
		}

		try {
			const value =
				decodeAscii(bytes, start, length) ?? decoder.decode(bytes.subarray(start, start + length));
			stringCache[cacheIndex] = {
				bytes: new Uint8Array(bytes.subarray(start, start + length)),
				value
			};
			return value;
		} catch {
			throw new DecodeError(offset, 'string payload is not well-formed UTF-8');
		}
	}

	try {
		return decoder.decode(bytes.subarray(start, start + length));
	} catch {
		throw new DecodeError(offset, 'string payload is not well-formed UTF-8');
	}
}

function decodeAscii(bytes: Uint8Array, start: number, length: number): string | undefined {
	const codes = new Array<number>(length);
	for (let index = 0; index < length; index++) {
		const byte = bytes[start + index] as number;
		if (byte >= 0x80) {
			return undefined;
		}
		codes[index] = byte;
	}
	return String.fromCharCode(...codes);
}

export function validateUtf8(bytes: Uint8Array, offset = 0): void {
	decodeUtf8(bytes, offset);
}

export function encodeUtf8(value: string): Uint8Array {
	for (let index = 0; index < value.length; index++) {
		const codeUnit = value.charCodeAt(index);
		if (codeUnit >= 0xd800 && codeUnit <= 0xdbff) {
			const nextCodeUnit = value.charCodeAt(index + 1);
			if (!(nextCodeUnit >= 0xdc00 && nextCodeUnit <= 0xdfff)) {
				throw new EncodeError('string contains an unpaired UTF-16 surrogate');
			}
			index++;
		} else if (codeUnit >= 0xdc00 && codeUnit <= 0xdfff) {
			throw new EncodeError('string contains an unpaired UTF-16 surrogate');
		}
	}

	return encoder.encode(value);
}
