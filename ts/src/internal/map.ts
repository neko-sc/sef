export function compareEncodedBytes(left: Uint8Array, right: Uint8Array): number {
	return compareEncodedByteRanges(left, 0, left.length, right, 0, right.length);
}

export function compareEncodedByteRanges(
	left: Uint8Array,
	leftStart: number,
	leftEnd: number,
	right: Uint8Array,
	rightStart: number,
	rightEnd: number
): number {
	const sharedLength = Math.min(leftEnd - leftStart, rightEnd - rightStart);
	for (let index = 0; index < sharedLength; index++) {
		const difference = (left[leftStart + index] as number) - (right[rightStart + index] as number);
		if (difference !== 0) {
			return difference;
		}
	}
	return leftEnd - leftStart - (rightEnd - rightStart);
}
