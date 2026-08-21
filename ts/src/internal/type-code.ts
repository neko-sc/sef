export const TYPE_BOOL = 0x01;
export const TYPE_ANY = 0x02;
export const TYPE_OPTION = 0x03;

export const TYPE_UINT8 = 0x10;
export const TYPE_UINT16 = 0x11;
export const TYPE_UINT32 = 0x12;
export const TYPE_UINT64 = 0x13;

export const TYPE_INT8 = 0x18;
export const TYPE_INT16 = 0x19;
export const TYPE_INT32 = 0x1a;
export const TYPE_INT64 = 0x1b;

export const TYPE_FLOAT32 = 0x20;
export const TYPE_FLOAT64 = 0x21;

export const TYPE_BYTES = 0x30;
export const TYPE_STRING = 0x31;

export const TYPE_ARRAY = 0x40;
export const TYPE_MAP = 0x41;
export const TYPE_UNION = 0x42;

export const TYPE_TIMESTAMP = 0xc0;
export const TYPE_DURATION = 0xc1;
export const TYPE_UUID = 0xc2;

export type ScalarDescriptorByte =
	| typeof TYPE_BOOL
	| typeof TYPE_UINT8
	| typeof TYPE_UINT16
	| typeof TYPE_UINT32
	| typeof TYPE_UINT64
	| typeof TYPE_INT8
	| typeof TYPE_INT16
	| typeof TYPE_INT32
	| typeof TYPE_INT64
	| typeof TYPE_FLOAT32
	| typeof TYPE_FLOAT64
	| typeof TYPE_BYTES
	| typeof TYPE_STRING;

export type KnownTagByte = typeof TYPE_TIMESTAMP | typeof TYPE_DURATION | typeof TYPE_UUID;

export function isScalarDescriptorByte(typeByte: number): typeByte is ScalarDescriptorByte {
	return (
		typeByte === TYPE_BOOL ||
		(typeByte >= TYPE_UINT8 && typeByte <= TYPE_UINT64) ||
		(typeByte >= TYPE_INT8 && typeByte <= TYPE_INT64) ||
		typeByte === TYPE_FLOAT32 ||
		typeByte === TYPE_FLOAT64 ||
		typeByte === TYPE_BYTES ||
		typeByte === TYPE_STRING
	);
}

export function isValidMapKeyTypeByte(typeByte: number): boolean {
	return (
		typeByte === TYPE_BOOL ||
		(typeByte >= TYPE_UINT8 && typeByte <= TYPE_UINT64) ||
		(typeByte >= TYPE_INT8 && typeByte <= TYPE_INT64) ||
		typeByte === TYPE_BYTES ||
		typeByte === TYPE_STRING
	);
}

export function isTagByte(typeByte: number): boolean {
	return typeByte >= 0xc0 && typeByte <= 0xff;
}

export function isKnownTagByte(typeByte: number): typeByte is KnownTagByte {
	return typeByte === TYPE_TIMESTAMP || typeByte === TYPE_DURATION || typeByte === TYPE_UUID;
}
