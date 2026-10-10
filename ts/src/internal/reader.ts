import { DecodeError } from '../errors.js';
import {
	resolveDecodeOptions,
	type DecodeOptions,
	type ResolvedDecodeOptions
} from '../options.js';

export class Reader {
	readonly input: Uint8Array;
	readonly limits: ResolvedDecodeOptions;
	offset = 0;

	readonly #view: DataView;
	#depth = 0;
	#peakDepth = 0;
	#peakDescriptorDepth = 0;
	#totalElements = 0;

	constructor(input: Uint8Array, options?: DecodeOptions) {
		this.input = input;
		this.limits = resolveDecodeOptions(options);
		this.#view = new DataView(input.buffer, input.byteOffset, input.byteLength);
	}

	get view(): DataView {
		return this.#view;
	}

	remaining(): number {
		return this.input.length - this.offset;
	}

	enterDepth(): void {
		this.#depth++;
		if (this.#depth > this.limits.maxDepth) {
			this.#depth--;
			throw new DecodeError(this.offset, `nesting exceeds depth limit ${this.limits.maxDepth}`);
		}
		if (this.#depth > this.#peakDepth) {
			this.#peakDepth = this.#depth;
		}
	}

	/** Checks the option and array bytes seen so far in one value head (RFC 10.2.1). */
	checkDescriptorDepth(depth: number): void {
		if (depth > this.limits.maxDepth) {
			throw new DecodeError(
				this.offset,
				`descriptor nesting exceeds depth limit ${this.limits.maxDepth}`
			);
		}
		if (depth > this.#peakDescriptorDepth) {
			this.#peakDescriptorDepth = depth;
		}
	}

	/** Deepest value nesting and value-head nesting reached so far. */
	get peak(): { readonly depth: number; readonly descriptorDepth: number } {
		return { depth: this.#peakDepth, descriptorDepth: this.#peakDescriptorDepth };
	}

	leaveDepth(): void {
		this.#depth--;
	}

	get totalElements(): number {
		return this.#totalElements;
	}

	restoreTotalElements(totalElements: number): void {
		this.#totalElements = totalElements;
	}

	consumeContainerElements(count: number): void {
		this.#totalElements += count + 1;
		if (this.#totalElements > this.limits.maxTotalElements) {
			throw new DecodeError(
				this.offset,
				`total element count ${this.#totalElements} exceeds limit ${this.limits.maxTotalElements}`
			);
		}
	}

	peekU8(): number {
		this.#need(1);
		return this.input[this.offset] as number;
	}

	u8(): number {
		this.#need(1);
		return this.input[this.offset++] as number;
	}

	i8(): number {
		this.#need(1);
		return this.#view.getInt8(this.offset++);
	}

	u16le(): number {
		this.#need(2);
		const value = this.#view.getUint16(this.offset, true);
		this.offset += 2;
		return value;
	}

	i16le(): number {
		this.#need(2);
		const value = this.#view.getInt16(this.offset, true);
		this.offset += 2;
		return value;
	}

	u32le(): number {
		this.#need(4);
		const value = this.#view.getUint32(this.offset, true);
		this.offset += 4;
		return value;
	}

	i32le(): number {
		this.#need(4);
		const value = this.#view.getInt32(this.offset, true);
		this.offset += 4;
		return value;
	}

	u64le(): bigint {
		this.#need(8);
		const value = this.#view.getBigUint64(this.offset, true);
		this.offset += 8;
		return value;
	}

	i64le(): bigint {
		this.#need(8);
		const value = this.#view.getBigInt64(this.offset, true);
		this.offset += 8;
		return value;
	}

	f32le(): number {
		this.#need(4);
		const value = this.#view.getFloat32(this.offset, true);
		this.offset += 4;
		return value;
	}

	f64le(): number {
		this.#need(8);
		const value = this.#view.getFloat64(this.offset, true);
		this.offset += 8;
		return value;
	}

	skip(length: number): void {
		this.#need(length);
		this.offset += length;
	}

	bytes(length: number): Uint8Array {
		this.#need(length);
		const bytes = this.input.subarray(this.offset, this.offset + length);
		this.offset += length;
		return bytes;
	}

	slice(start: number, end: number): Uint8Array {
		return this.input.subarray(start, end);
	}

	#need(length: number): void {
		if (this.remaining() < length) {
			throw new DecodeError(
				this.offset,
				`truncated: need ${length} bytes, have ${this.remaining()}`
			);
		}
	}
}
