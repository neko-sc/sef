export function parseHex(hex: string): Uint8Array {
	if (hex === '') {
		return new Uint8Array();
	}
	return Uint8Array.from(hex.split(' '), (byte) => Number.parseInt(byte, 16));
}
