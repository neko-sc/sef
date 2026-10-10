import { DecodeError } from '../errors.js';
import { Reader } from './reader.js';
import {
	isKnownTagByte,
	isScalarDescriptorByte,
	isTagByte,
	TYPE_ANY,
	TYPE_ARRAY,
	TYPE_MAP,
	TYPE_OPTION,
	TYPE_UINT8,
	TYPE_UNION,
	type KnownTagByte,
	type ScalarDescriptorByte
} from './type-code.js';

export type Desc =
	| { readonly typeByte: ScalarDescriptorByte }
	| { readonly typeByte: typeof TYPE_ANY }
	| { readonly typeByte: typeof TYPE_OPTION; readonly inner: Desc }
	| { readonly typeByte: typeof TYPE_ARRAY; readonly inner: Desc }
	| { readonly typeByte: typeof TYPE_MAP }
	| { readonly typeByte: typeof TYPE_UNION }
	| { readonly typeByte: KnownTagByte };

/**
 * Parses one descriptor. Option and array bytes form a flat chain, so the
 * chain is read in a loop and limited on its own, never added to value depth;
 * a long chain under a raised limit must not overflow the stack.
 */
export function parseDescriptor(reader: Reader): Desc {
	const start = reader.offset;
	let depth = 0;
	let typeByte = reader.u8();
	while (typeByte === TYPE_OPTION || typeByte === TYPE_ARRAY) {
		if (typeByte === TYPE_OPTION && reader.peekU8() === TYPE_ANY) {
			throw new DecodeError(reader.offset, 'descriptor sequence 03 02: option(any) is invalid');
		}
		if (typeByte === TYPE_ARRAY && reader.peekU8() === TYPE_UINT8) {
			throw new DecodeError(reader.offset, 'descriptor sequence 40 10: array(uint8) is invalid');
		}
		depth++;
		reader.checkDescriptorDepth(depth);
		typeByte = reader.u8();
	}
	let descriptor = parseTerminal(reader, typeByte);
	for (let index = start + depth - 1; index >= start; index--) {
		descriptor = {
			typeByte: reader.input[index] as typeof TYPE_OPTION | typeof TYPE_ARRAY,
			inner: descriptor
		};
	}
	return descriptor;
}

function parseTerminal(reader: Reader, typeByte: number): Desc {
	if (
		isScalarDescriptorByte(typeByte) ||
		typeByte === TYPE_ANY ||
		typeByte === TYPE_MAP ||
		typeByte === TYPE_UNION ||
		isKnownTagByte(typeByte)
	) {
		return { typeByte };
	}
	if (isTagByte(typeByte)) {
		throw new DecodeError(reader.offset, `unknown tag type byte 0x${hex(typeByte)}`);
	}
	throw new DecodeError(reader.offset, `reserved type byte 0x${hex(typeByte)}`);
}

function hex(value: number): string {
	return value.toString(16).toUpperCase().padStart(2, '0');
}
