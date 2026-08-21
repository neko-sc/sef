import { EncodeError } from '../errors.js';

const textEncoder = new TextEncoder();
const STRING_CACHE_SIZE = 4096;
const encodedStringCache = new Map<string, Uint8Array>();
const writerPool: Writer[] = [];
const MAX_POOLED_WRITERS = 16;
const MAX_POOLED_WRITER_CAPACITY = 1 << 20;

// V8 stores typed arrays over 64 bytes in malloc'd off-heap backing stores, which dominates
// small-message encode cost. Results are carved from a shared slab instead (each result views a
// distinct region, like Node's Buffer pool); oversized results get a dedicated allocation.
const SLAB_SIZE = 1 << 16;
const MAX_SLAB_RESULT = SLAB_SIZE >> 2;
let resultSlab = new Uint8Array(SLAB_SIZE);
let resultSlabOffset = 0;

function isDetached(buffer: ArrayBuffer): boolean {
	return (buffer as ArrayBuffer & { readonly detached: boolean }).detached;
}

function allocateResult(length: number): Uint8Array {
	if (length > MAX_SLAB_RESULT) {
		return new Uint8Array(length);
	}
	if (isDetached(resultSlab.buffer) || resultSlabOffset + length > SLAB_SIZE) {
		resultSlab = new Uint8Array(SLAB_SIZE);
		resultSlabOffset = 0;
	}
	try {
		const result = resultSlab.subarray(resultSlabOffset, resultSlabOffset + length);
		resultSlabOffset += length;
		return result;
	} catch (error) {
		if (!isDetached(resultSlab.buffer)) {
			throw error;
		}
		resultSlab = new Uint8Array(SLAB_SIZE);
		resultSlabOffset = length;
		return resultSlab.subarray(0, length);
	}
}

export function acquireWriter(): Writer {
	return writerPool.pop() ?? new Writer();
}

export function releaseWriter(writer: Writer): void {
	writer.reset();
	if (writer.capacity <= MAX_POOLED_WRITER_CAPACITY && writerPool.length < MAX_POOLED_WRITERS) {
		writerPool.push(writer);
	}
}

export function encodeStringPayload(value: string): Uint8Array {
	const cached = encodedStringCache.get(value);
	if (cached !== undefined) {
		return cached;
	}
	const writer = acquireWriter();
	try {
		writer.string(value);
		return writer.finish();
	} finally {
		releaseWriter(writer);
	}
}

export class Writer {
	#buffer: Uint8Array;
	#view: DataView;
	#length = 0;

	constructor(initialCapacity = 64) {
		this.#buffer = new Uint8Array(initialCapacity);
		this.#view = new DataView(this.#buffer.buffer);
	}

	get capacity(): number {
		return this.#buffer.length;
	}

	reserve(additionalLength: number): void {
		this.#ensureCapacity(additionalLength);
	}

	reset(): void {
		this.#length = 0;
	}

	u8(value: number): void {
		this.#ensureCapacity(1);
		this.#buffer[this.#length++] = value;
	}

	i8(value: number): void {
		this.#ensureCapacity(1);
		this.#view.setInt8(this.#length, value);
		this.#length++;
	}

	u16le(value: number): void {
		this.#ensureCapacity(2);
		this.#view.setUint16(this.#length, value, true);
		this.#length += 2;
	}

	i16le(value: number): void {
		this.#ensureCapacity(2);
		this.#view.setInt16(this.#length, value, true);
		this.#length += 2;
	}

	u32le(value: number): void {
		this.#ensureCapacity(4);
		this.#view.setUint32(this.#length, value, true);
		this.#length += 4;
	}

	i32le(value: number): void {
		this.#ensureCapacity(4);
		this.#view.setInt32(this.#length, value, true);
		this.#length += 4;
	}

	u64le(value: bigint): void {
		this.#ensureCapacity(8);
		this.#view.setBigUint64(this.#length, value, true);
		this.#length += 8;
	}

	i64le(value: bigint): void {
		this.#ensureCapacity(8);
		this.#view.setBigInt64(this.#length, value, true);
		this.#length += 8;
	}

	f32le(value: number): void {
		this.#ensureCapacity(4);
		this.#view.setFloat32(this.#length, value, true);
		this.#length += 4;
	}

	f64le(value: number): void {
		this.#ensureCapacity(8);
		this.#view.setFloat64(this.#length, value, true);
		this.#length += 8;
	}

	vlq(value: number): void {
		if (!Number.isInteger(value) || value < 0 || value > 0xffff_ffff) {
			throw new RangeError('VLQ value must be an integer from 0 through 2^32-1');
		}
		if (value < 0x80) {
			this.u8(value);
			return;
		}

		let remaining = value;
		let byteCount = 1;
		while (remaining >= 0x80) {
			remaining = Math.floor(remaining / 128) - 1;
			byteCount++;
		}
		this.#ensureCapacity(byteCount);
		let offset = this.#length + byteCount - 1;
		this.#buffer[offset] = value & 0x7f;
		remaining = Math.floor(value / 128);
		while (remaining > 0) {
			remaining--;
			this.#buffer[--offset] = 0x80 + (remaining & 0x7f);
			remaining = Math.floor(remaining / 128);
		}
		this.#length += byteCount;
	}

	string(value: string): void {
		if (value.length > 0 && value.length <= 64) {
			const cached = encodedStringCache.get(value);
			if (cached !== undefined) {
				this.bytes(cached);
				return;
			}
			const start = this.#length;
			this.#writeString(value);
			if (encodedStringCache.size >= STRING_CACHE_SIZE) {
				let deleteCount = STRING_CACHE_SIZE >> 1;
				for (const key of encodedStringCache.keys()) {
					encodedStringCache.delete(key);
					if (--deleteCount === 0) {
						break;
					}
				}
			}
			encodedStringCache.set(value, this.#buffer.slice(start, this.#length));
			return;
		}
		this.#writeString(value);
	}

	#writeString(value: string): void {
		let ascii = true;
		for (let index = 0; index < value.length; index++) {
			if (value.charCodeAt(index) >= 0x80) {
				ascii = false;
				break;
			}
		}
		if (ascii) {
			this.vlq(value.length);
			this.#ensureCapacity(value.length);
			for (let index = 0; index < value.length; index++) {
				this.#buffer[this.#length + index] = value.charCodeAt(index);
			}
			this.#length += value.length;
			return;
		}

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

		this.#ensureCapacity(5 + value.length * 3);
		const payloadOffset = this.#length + 5;
		const result = textEncoder.encodeInto(value, this.#buffer.subarray(payloadOffset));
		const encodedLength = result.written;
		let remaining = encodedLength;
		let byteCount = 1;
		while (remaining >= 0x80) {
			remaining = Math.floor(remaining / 128) - 1;
			byteCount++;
		}
		this.#buffer.copyWithin(this.#length + byteCount, payloadOffset, payloadOffset + encodedLength);
		let offset = this.#length + byteCount - 1;
		this.#buffer[offset] = encodedLength & 0x7f;
		remaining = Math.floor(encodedLength / 128);
		while (remaining > 0) {
			remaining--;
			this.#buffer[--offset] = 0x80 + (remaining & 0x7f);
			remaining = Math.floor(remaining / 128);
		}
		this.#length += byteCount + encodedLength;
	}

	bytes(value: Uint8Array): void {
		const length = value.length;
		this.#ensureCapacity(length);
		if (length <= 16) {
			const buffer = this.#buffer;
			const offset = this.#length;
			for (let index = 0; index < length; index++) {
				buffer[offset + index] = value[index] as number;
			}
			this.#length = offset + length;
			return;
		}
		this.#buffer.set(value, this.#length);
		this.#length += length;
	}

	float64Array(value: Float64Array): void {
		this.bytes(new Uint8Array(value.buffer, value.byteOffset, value.byteLength));
	}

	uint64Array(value: BigUint64Array): void {
		this.bytes(new Uint8Array(value.buffer, value.byteOffset, value.byteLength));
	}

	finish(): Uint8Array {
		const length = this.#length;
		const result = allocateResult(length);
		if (length <= 64) {
			const buffer = this.#buffer;
			for (let index = 0; index < length; index++) {
				result[index] = buffer[index] as number;
			}
			return result;
		}
		result.set(this.#buffer.subarray(0, length));
		return result;
	}

	#ensureCapacity(additionalLength: number): void {
		const requiredLength = this.#length + additionalLength;
		if (requiredLength <= this.#buffer.length) {
			return;
		}

		let capacity = Math.max(1, this.#buffer.length);
		while (capacity < requiredLength) {
			capacity *= 2;
		}
		const buffer = new Uint8Array(capacity);
		buffer.set(this.#buffer);
		this.#buffer = buffer;
		this.#view = new DataView(buffer.buffer);
	}
}
