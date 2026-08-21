import { Time } from '@neko-sc/time';
import { bench, describe } from 'vitest';
import {
	array,
	bool,
	decode,
	encode,
	float64,
	map,
	option,
	string,
	struct,
	timestamp,
	uint32,
	uint64
} from '../src/index.js';
import type { Schema } from '../src/index.js';

function benchmarkCodec<T>(name: string, schema: Schema<T>, value: T): void {
	const sefEncoded = encode(schema, value);
	const jsonString = JSON.stringify(value, (_key, v) =>
		typeof v === 'bigint' ? v.toString() : (v as unknown)
	);

	describe(name, () => {
		bench('sef encode', () => {
			encode(schema, value);
		});

		bench('json encode', () => {
			JSON.stringify(value, (_key, v) => (typeof v === 'bigint' ? v.toString() : (v as unknown)));
		});

		bench('sef decode', () => {
			decode(schema, sefEncoded);
		});

		bench('json decode', () => {
			JSON.parse(jsonString) as unknown;
		});
	});
}

const tags = ['alpha', 'beta', 'gamma', 'delta'];
const nestedStructSchema = struct({
	id: uint64,
	name: string,
	email: option(string),
	active: bool,
	balance: float64,
	tags: array(string),
	meta: map(string, string),
	joined: timestamp
});
benchmarkCodec('nested struct', nestedStructSchema, {
	id: 982451653n,
	name: 'benchmark subject',
	email: 'subject@example.com',
	active: true,
	balance: 1234.5625,
	tags,
	meta: new Map([
		['region', 'ap-northeast-2'],
		['tier', 'gold'],
		['ref', 'd34db33f']
	]),
	joined: Time.unix(1719100800n, 0)
});

const flatStructSchema = struct({
	id: uint64,
	name: string,
	email: option(string),
	active: bool,
	balance: float64,
	tags: array(string),
	joined: timestamp
});
benchmarkCodec('flat struct', flatStructSchema, {
	id: 982451653n,
	name: 'benchmark subject',
	email: 'subject@example.com',
	active: true,
	balance: 1234.5625,
	tags,
	joined: Time.unix(1719100800n, 0)
});

benchmarkCodec(
	'uint array',
	array(uint64),
	Array.from({ length: 4096 }, (_, index) => BigInt(index) * 2654435761n)
);

benchmarkCodec(
	'float array',
	array(float64),
	Array.from({ length: 4096 }, (_, index) => index * 1.618033988749)
);

benchmarkCodec(
	'string array',
	array(string),
	Array.from(
		{ length: 512 },
		(_, index) => `payload-item-with-some-length-${String.fromCharCode(97 + (index % 26))}`
	)
);

benchmarkCodec(
	'map',
	map(string, uint32),
	new Map(
		Array.from({ length: 64 }, (_, index) => [
			`key-${String.fromCharCode(97 + (index % 26))}${String.fromCharCode(
				97 + (Math.floor(index / 26) % 26)
			)}${String.fromCharCode(48 + (index % 10))}`,
			index * 7
		])
	)
);
