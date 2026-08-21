export class DecodeError extends Error {
	readonly offset: number;

	constructor(offset: number, message: string) {
		super(`sef: invalid input at offset ${offset}: ${message}`);
		this.name = 'DecodeError';
		this.offset = offset;
	}
}

export class EncodeError extends Error {
	readonly path: readonly (string | number)[];

	constructor(message: string, path: readonly (string | number)[] = []) {
		super(`sef: cannot encode: ${message}`);
		this.name = 'EncodeError';
		this.path = Object.freeze([...path]);
	}
}
