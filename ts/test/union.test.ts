import { describe, expect, test } from 'vitest';
import {
	any,
	array,
	decode,
	DecodeError,
	encode,
	EncodeError,
	lazy,
	map,
	option,
	raw,
	RawValue,
	string,
	struct,
	uint8,
	union,
	validate,
	type Schema
} from '../src/index.js';
import { parseHex } from './hex.js';

describe('union structural validation', () => {
	test.each([
		'42 01 61 10 07',
		'42 01 78 42 01 79 01 01',
		'03 42 01 01 61 10 07',
		'03 42 00',
		'40 42 02 01 61 10 07 01 62 31 01 78',
		'42 01 78 41 01 31 01 61 01 01'
	])('accepts canonical union value %s', (value) => {
		const bytes = parseHex(value);
		expect(() => validate(bytes)).not.toThrow();
		expect(() => new RawValue(bytes)).not.toThrow();
	});

	test.each([
		['truncated name length', '42'],
		['truncated name', '42 02 61'],
		['empty name', '42 00 10 07'],
		['invalid UTF-8 name', '42 02 C0 80 10 07'],
		['malformed VLQ name length', '42 FF FF FF FF FF 10 07'],
		['truncated child', '42 01 61 10'],
		['union map key', '41 01 42 01 61 10 07 01 00'],
		['reserved child type', '42 01 61 04'],
		['trailing child bytes', '42 01 61 10 07 00']
	])('rejects %s', (_, value) => {
		const bytes = parseHex(value);
		expect(() => validate(bytes)).toThrow(DecodeError);
		expect(() => new RawValue(bytes)).toThrow(DecodeError);
	});

	test('enforces union limits', () => {
		const value = parseHex('42 01 61 10 07');
		expect(() => validate(value, { maxByteLength: 1 })).not.toThrow();
		expect(() => validate(value, { maxTotalElements: 2 })).not.toThrow();
		expect(() => validate(value, { maxTotalElements: 1 })).toThrow(DecodeError);
		expect(() => validate(parseHex('42 02 61 62 10 07'), { maxByteLength: 1 })).toThrow(
			DecodeError
		);
		expect(() => validate(parseHex('42 01 78 42 01 79 10 07'), { maxDepth: 1 })).toThrow(
			DecodeError
		);
	});
});

describe('union schema', () => {
	test('encodes exact scalar, map, nested, option, and array bytes', () => {
		const scalar = union({ a: uint8 });
		expect(encode(scalar, { variant: 'a', value: 7 })).toEqual(parseHex('42 01 61 10 07'));

		const mapped = union({ values: map(string, uint8) });
		expect(encode(mapped, { variant: 'values', value: new Map([['a', 1]]) })).toEqual(
			parseHex('42 06 76 61 6C 75 65 73 41 01 31 01 61 10 01')
		);

		const nested = union({ child: scalar });
		expect(encode(nested, { variant: 'child', value: { variant: 'a', value: 7 } })).toEqual(
			parseHex('42 05 63 68 69 6C 64 42 01 61 10 07')
		);

		const optional = option(scalar);
		expect(encode(optional, { variant: 'a', value: 7 })).toEqual(parseHex('03 42 01 01 61 10 07'));
		expect(encode(optional, null)).toEqual(parseHex('03 42 00'));

		const values = array(scalar);
		expect(
			encode(values, [
				{ variant: 'a', value: 7 },
				{ variant: 'a', value: 8 }
			])
		).toEqual(parseHex('40 42 02 01 61 10 07 01 61 10 08'));
	});

	test('supports array(any), unicode names, and raw variants', () => {
		const dynamic = union({ items: array(any) });
		const dynamicValue = {
			variant: 'items' as const,
			value: [new RawValue(parseHex('10 01')), new RawValue(parseHex('31 01 78'))]
		};
		expect(encode(dynamic, dynamicValue)).toEqual(
			parseHex('42 05 69 74 65 6D 73 40 02 02 10 01 31 01 78')
		);
		expect(
			decode(dynamic, encode(dynamic, dynamicValue)).value[0]?.equals(dynamicValue.value[0]!)
		).toBe(true);

		const unicode = union({ 你好世: string });
		const unicodeValue = { variant: '你好世' as const, value: '世界' };
		expect(decode(unicode, encode(unicode, unicodeValue))).toEqual(unicodeValue);

		const passthrough = union({ value: raw });
		const rawValue = { variant: 'value' as const, value: new RawValue(parseHex('10 07')) };
		const decoded = decode(passthrough, encode(passthrough, rawValue));
		expect(decoded.variant).toBe('value');
		expect(decoded.value.equals(rawValue.value)).toBe(true);
	});

	test('rejects invalid schema definitions', () => {
		expect(() => union({})).toThrow(EncodeError);
		expect(() => union({ '': string })).toThrow(EncodeError);
		expect(() => union({ dynamic: any })).toThrow(EncodeError);
	});

	test('validates runtime union values with paths', () => {
		const schema = union({ text: string });
		const cases: readonly [unknown, readonly string[]][] = [
			[{}, ['variant']],
			[{ variant: 1, value: 'x' }, ['variant']],
			[{ variant: 'other', value: 'x' }, ['variant']],
			[{ variant: 'text' }, ['value']]
		];
		for (const [value, path] of cases) {
			try {
				encode(schema, value as never);
				expect.fail('encoding should fail');
			} catch (error) {
				expect(error).toBeInstanceOf(EncodeError);
				expect((error as EncodeError).path).toEqual(path);
			}
		}
	});

	test('rejects unknown variants and mismatched child descriptors on decode', () => {
		const schema = union({ known: uint8 });
		expect(() => decode(schema, parseHex('42 07 75 6E 6B 6E 6F 77 6E 10 01'))).toThrow(
			/unknown union variant "unknown"/
		);
		expect(() => decode(schema, parseHex('42 05 6B 6E 6F 77 6E 31 01 78'))).toThrow(
			/descriptor does not match schema uint8/
		);
	});

	test('defers lazy any rejection until use', () => {
		const schema = union({ dynamic: lazy(() => any) });
		expect(() =>
			encode(schema, { variant: 'dynamic', value: new RawValue(parseHex('10 01')) })
		).toThrow(EncodeError);
		expect(() => decode(schema, parseHex('42 07 64 79 6E 61 6D 69 63 10 01'))).toThrow(DecodeError);
	});

	test('round-trips recursive documents with stable bytes', () => {
		type DocumentNode =
			| { variant: 'text'; value: { content: string } }
			| { variant: 'group'; value: { children: DocumentNode[] } };
		const node: Schema<DocumentNode> = union({
			text: struct({ content: string }),
			group: struct({ children: array(lazy(() => node)) })
		});
		const value: DocumentNode = {
			variant: 'group',
			value: {
				children: [
					{ variant: 'text', value: { content: 'hi' } },
					{
						variant: 'group',
						value: { children: [{ variant: 'text', value: { content: 'yo' } }] }
					}
				]
			}
		};
		const expected = parseHex(
			'42 05 67 72 6F 75 70 41 01 31 08 63 68 69 6C 64 72 65 6E 40 42 02 04 74 65 78 74 41 01 31 07 63 6F 6E 74 65 6E 74 31 02 68 69 05 67 72 6F 75 70 41 01 31 08 63 68 69 6C 64 72 65 6E 40 42 01 04 74 65 78 74 41 01 31 07 63 6F 6E 74 65 6E 74 31 02 79 6F'
		);
		expect(encode(node, value)).toEqual(expected);
		expect(decode(node, expected)).toEqual(value);
	});

	test('keeps structural wire format open while typed schemas are closed', () => {
		const bytes = parseHex('42 06 66 75 74 75 72 65 10 01');
		expect(() => validate(bytes)).not.toThrow();
		expect(() => decode(union({ known: uint8 }), bytes)).toThrow(DecodeError);
	});
});
