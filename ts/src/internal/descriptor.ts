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

export function parseDescriptor(reader: Reader): Desc {
	const typeByte = reader.u8();
	if (isScalarDescriptorByte(typeByte)) {
		return { typeByte };
	}
	if (typeByte === TYPE_ANY || typeByte === TYPE_MAP || typeByte === TYPE_UNION) {
		return { typeByte };
	}
	if (typeByte === TYPE_OPTION) {
		if (reader.peekU8() === TYPE_ANY) {
			throw new DecodeError(reader.offset, 'descriptor sequence 03 02: option(any) is invalid');
		}
		reader.enterDepth();
		try {
			return { typeByte, inner: parseDescriptor(reader) };
		} finally {
			reader.leaveDepth();
		}
	}
	if (typeByte === TYPE_ARRAY) {
		if (reader.peekU8() === TYPE_UINT8) {
			throw new DecodeError(reader.offset, 'descriptor sequence 40 10: array(uint8) is invalid');
		}
		reader.enterDepth();
		try {
			return { typeByte, inner: parseDescriptor(reader) };
		} finally {
			reader.leaveDepth();
		}
	}
	if (isKnownTagByte(typeByte)) {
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
