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

export function descriptorForSchema(schema: Schema<unknown>): Uint8Array | undefined {
	return descriptorFor(schema, new Set());
}

function descriptorFor(
	schema: Schema<unknown>,
	active: Set<Schema<unknown>>
): Uint8Array | undefined {
	if (active.has(schema)) {
		throw new EncodeError('lazy schema descriptor cycle');
	}
	const meta = metaFor(schema);
	if (meta.kind === 'lazy') {
		active.add(schema);
		try {
			return descriptorFor(resolveLazySchema(schema), active);
		} finally {
			active.delete(schema);
		}
	}
	if (meta.kind === 'raw') {
		return undefined;
	}
	if (meta.kind === 'option' || meta.kind === 'array') {
		active.add(schema);
		try {
			const child = resolveLazySchema(meta.child);
			const childMeta = metaFor(child);
			if (meta.kind === 'option' && ['option', 'any', 'raw'].includes(childMeta.kind)) {
				throw new EncodeError(`option(${childMeta.kind}) is not supported`);
			}
			if (meta.kind === 'array' && (childMeta.kind === 'uint8' || childMeta.kind === 'raw')) {
				throw new EncodeError(
					childMeta.kind === 'uint8'
						? 'array(uint8) is invalid; use bytes'
						: 'raw has no static array element descriptor; use any'
				);
			}
			const descriptor = descriptorFor(meta.child, active);
			if (descriptor === undefined) {
				throw new EncodeError(`schema ${childMeta.kind} has no static descriptor`);
			}
			return Uint8Array.of(meta.kind === 'option' ? TYPE_OPTION : TYPE_ARRAY, ...descriptor);
		} finally {
			active.delete(schema);
		}
	}
	if (meta.kind === 'map' || meta.kind === 'struct') {
		return Uint8Array.of(TYPE_MAP);
	}
	if (meta.kind === 'union') {
		return Uint8Array.of(TYPE_UNION);
	}
	return meta.descriptor;
}
