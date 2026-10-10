import { EncodeError } from '../errors.js';
import type { Schema } from '../schema.js';
import { TYPE_ARRAY, TYPE_MAP, TYPE_OPTION, TYPE_UNION } from './type-code.js';

export type ScalarKind =
	| 'bool'
	| 'uint8'
	| 'uint16'
	| 'uint32'
	| 'uint64'
	| 'int8'
	| 'int16'
	| 'int32'
	| 'int64'
	| 'float32'
	| 'float64'
	| 'bytes'
	| 'string'
	| 'timestamp'
	| 'duration'
	| 'uuid'
	| 'any';

export interface InternalField {
	readonly name: string;
	readonly schema: Schema<unknown>;
	readonly encodedKey: Uint8Array;
	readonly display: string;
}

export interface InternalUnionVariant {
	readonly schema: Schema<unknown>;
	readonly encodedName: Uint8Array;
}

export type InternalMeta =
	| {
			readonly kind: ScalarKind;
			readonly descriptor: Uint8Array;
			readonly mapKey: boolean;
	  }
	| { readonly kind: 'raw' }
	| { readonly kind: 'option'; readonly child: Schema<unknown> }
	| { readonly kind: 'array'; readonly child: Schema<unknown> }
	| { readonly kind: 'map'; readonly key: Schema<unknown>; readonly value: Schema<unknown> }
	| { readonly kind: 'struct'; readonly fields: readonly InternalField[] }
	| { readonly kind: 'union'; readonly variants: ReadonlyMap<string, InternalUnionVariant> }
	| {
			readonly kind: 'lazy';
			readonly factory: () => Schema<unknown>;
			resolved?: Schema<unknown>;
			resolving: boolean;
	  };

const schemaMeta = new WeakMap<object, InternalMeta>();

export function registerSchema(token: object, meta: InternalMeta): void {
	schemaMeta.set(token, meta);
}

export function metaFor(schema: unknown): InternalMeta {
	if ((typeof schema !== 'object' && typeof schema !== 'function') || schema === null) {
		throw new TypeError('expected a SEF schema');
	}
	const meta = schemaMeta.get(schema);
	if (meta === undefined) {
		throw new TypeError('expected a SEF schema');
	}
	return meta;
}

export function tryMetaFor(schema: unknown): InternalMeta | undefined {
	if ((typeof schema !== 'object' && typeof schema !== 'function') || schema === null) {
		return undefined;
	}
	return schemaMeta.get(schema);
}

export function resolveLazySchema(schema: Schema<unknown>): Schema<unknown> {
	let current = schema;
	const seen = new Set<Schema<unknown>>();
	const resolving: Extract<InternalMeta, { kind: 'lazy' }>[] = [];
	try {
		while (true) {
			const meta = metaFor(current);
			if (meta.kind !== 'lazy') {
				return current;
			}
			if (seen.has(current)) {
				throw new EncodeError('lazy schema resolution cycle');
			}
			seen.add(current);
			if (meta.resolved !== undefined) {
				current = meta.resolved;
				continue;
			}
			if (meta.resolving) {
				throw new EncodeError('lazy schema resolution cycle');
			}
			meta.resolving = true;
			resolving.push(meta);
			const resolved = meta.factory();
			metaFor(resolved);
			meta.resolved = resolved;
			current = meta.resolved;
		}
	} finally {
		for (const meta of resolving) {
			meta.resolving = false;
		}
	}
}

/**
 * Option and array descriptors form a flat byte chain, so the chain is walked
 * in a loop: a deep finite schema must reach the depth limit check instead of
 * overflowing the stack.
 */
export function descriptorForSchema(schema: Schema<unknown>): Uint8Array | undefined {
	const chain: number[] = [];
	const visited = new Set<Schema<unknown>>();
	let current = schema;
	while (true) {
		if (visited.has(current)) {
			throw new EncodeError('lazy schema descriptor cycle');
		}
		visited.add(current);
		const meta = metaFor(current);
		switch (meta.kind) {
			case 'lazy':
				current = resolveLazySchema(current);
				continue;
			case 'raw':
				return undefined;
			case 'option':
			case 'array': {
				const childKind = metaFor(resolveLazySchema(meta.child)).kind;
				if (meta.kind === 'option' && ['option', 'any', 'raw'].includes(childKind)) {
					throw new EncodeError(`option(${childKind}) is not supported`);
				}
				if (meta.kind === 'array' && (childKind === 'uint8' || childKind === 'raw')) {
					throw new EncodeError(
						childKind === 'uint8'
							? 'array(uint8) is invalid; use bytes'
							: 'raw has no static array element descriptor; use any'
					);
				}
				chain.push(meta.kind === 'option' ? TYPE_OPTION : TYPE_ARRAY);
				current = meta.child;
				continue;
			}
			case 'map':
			case 'struct':
				chain.push(TYPE_MAP);
				break;
			case 'union':
				chain.push(TYPE_UNION);
				break;
			default:
				chain.push(...meta.descriptor);
		}
		return Uint8Array.from(chain);
	}
}
