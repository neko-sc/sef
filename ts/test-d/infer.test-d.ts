import {
	any,
	array,
	field,
	float32,
	int64,
	key,
	map,
	option,
	string,
	struct,
	uint8,
	uint64,
	union,
	type Infer,
	type Schema
} from '../src/index.js';

type Equal<Left, Right> =
	(<T>() => T extends Left ? 1 : 2) extends <T>() => T extends Right ? 1 : 2 ? true : false;
type Assert<Value extends true> = Value;

export type Uint64IsBigint = Assert<Equal<Infer<typeof uint64>, bigint>>;
export type Int64IsBigint = Assert<Equal<Infer<typeof int64>, bigint>>;

const optionalString = option(string);
export type OptionIsNullable = Assert<Equal<Infer<typeof optionalString>, string | null>>;

const stringMap = map(string, uint64);
void stringMap;
export type MapIsTyped = Assert<Equal<Infer<typeof stringMap>, Map<string, bigint>>>;

const stringArray = array(string);
void stringArray;
export type ArrayIsTyped = Assert<Equal<Infer<typeof stringArray>, string[]>>;

// @ts-expect-error nested option schemas are intentionally unsupported
option(optionalString);
// @ts-expect-error array(uint8) is invalid; bytes is the canonical representation
array(uint8);
// @ts-expect-error option(any) cannot express typed absence
option(any);

const renamed = struct({ property: field(string, 'wire') });
export type FieldIsUnwrapped = Assert<Equal<Infer<typeof renamed>, { property: string }>>;

// @ts-expect-error schema metadata is intentionally opaque
void string.kind;
// @ts-expect-error schema metadata is intentionally opaque
void string.descriptor;
// @ts-expect-error struct metadata is intentionally opaque
void renamed.fields;
const variants: Schema<{ variant: 'text'; value: string } | { variant: 'count'; value: number }> =
	union({ text: string, count: uint8 });
export type UnionIsDiscriminated = Assert<
	Equal<
		Infer<typeof variants>,
		{ variant: 'text'; value: string } | { variant: 'count'; value: number }
	>
>;
function narrowUnion(value: Infer<typeof variants>): string {
	switch (value.variant) {
		case 'text':
			return value.value;
		case 'count':
			return value.value.toString();
	}
}
void narrowUnion;

const singleVariant: Schema<{ variant: 'only'; value: number }> = union({ only: uint8 });
void singleVariant;
export type OneVariantUnion = Assert<
	Equal<Infer<typeof singleVariant>, { variant: 'only'; value: number }>
>;

const unionField = struct({ payload: field(variants, 'wire') });
void unionField;
export type FieldUnionComposition = Assert<
	Equal<Infer<typeof unionField>, { payload: Infer<typeof variants> }>
>;

const wrapped = field(string, 'wire');
// @ts-expect-error fields are not schemas
option(wrapped);
// @ts-expect-error fields are not schemas
array(wrapped);
// @ts-expect-error float schemas cannot be integer wire keys
key(float32, 1);
// @ts-expect-error string schemas cannot be integer wire keys
key(string, 1);
