export interface DecodeOptions {
	rejectUnknownKeys?: boolean;
	maxDepth?: number;
	maxElements?: number;
	maxTotalElements?: number;
	maxByteLength?: number;
}

export interface EncodeOptions {
	maxDepth?: number;
}

export interface ResolvedDecodeOptions {
	rejectUnknownKeys: boolean;
	maxDepth: number;
	maxElements: number;
	maxTotalElements: number;
	maxByteLength: number;
}

const DEFAULT_MAX_DEPTH = 32;
const DEFAULT_MAX_ELEMENTS = 131_072;
const DEFAULT_MAX_BYTE_LENGTH = 67_108_864;
const TOTAL_ELEMENT_MULTIPLIER = 2;

const defaultDecodeOptions: ResolvedDecodeOptions = Object.freeze({
	rejectUnknownKeys: false,
	maxDepth: DEFAULT_MAX_DEPTH,
	maxElements: DEFAULT_MAX_ELEMENTS,
	maxTotalElements: DEFAULT_MAX_ELEMENTS * TOTAL_ELEMENT_MULTIPLIER,
	maxByteLength: DEFAULT_MAX_BYTE_LENGTH
});

export function resolveDecodeOptions(options?: DecodeOptions): ResolvedDecodeOptions {
	if (options === undefined) {
		return defaultDecodeOptions;
	}
	const maxElements = resolveLimit(options.maxElements, DEFAULT_MAX_ELEMENTS, 'maxElements');
	return {
		rejectUnknownKeys: options.rejectUnknownKeys ?? false,
		maxDepth: resolveLimit(options.maxDepth, DEFAULT_MAX_DEPTH, 'maxDepth'),
		maxElements,
		maxTotalElements: resolveLimit(
			options.maxTotalElements,
			Math.min(maxElements * TOTAL_ELEMENT_MULTIPLIER, Number.MAX_SAFE_INTEGER),
			'maxTotalElements'
		),
		maxByteLength: resolveLimit(options.maxByteLength, DEFAULT_MAX_BYTE_LENGTH, 'maxByteLength')
	};
}

export function resolveEncodeMaxDepth(options?: EncodeOptions): number {
	return resolveLimit(options?.maxDepth, DEFAULT_MAX_DEPTH, 'maxDepth');
}

function resolveLimit(value: number | undefined, fallback: number, name: string): number {
	const resolved = value === undefined ? fallback : value;
	if (!Number.isInteger(resolved) || resolved <= 0) {
		throw new RangeError(`${name} must be a positive finite integer`);
	}
	return resolved;
}
