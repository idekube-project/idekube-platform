import type { Rule } from './rules'
import type { Unit } from './units'

export interface JsonSchema {
  type?: string
  title?: string
  description?: string
  format?: string
  enum?: unknown[]
  items?: JsonSchema
  properties?: Record<string, JsonSchema>
  required?: string[]
  additionalProperties?: boolean | JsonSchema
  minimum?: number
  maximum?: number
  pattern?: string
  minLength?: number
  maxLength?: number
  $ref?: string
  $defs?: Record<string, JsonSchema>
  // What the backend adds for the form: see core/settings/schema.go.
  'x-order'?: string[]
  'x-unit'?: Unit
  'x-advanced'?: boolean
  'x-when'?: Record<string, string[]>
}

/**
 * How a field is edited:
 * - scalars: string, secret, integer, number, boolean, enum;
 * - multiselect: a list of enum strings chosen from known options;
 * - list: of plain strings; map: of strings, or of numbers when numeric;
 * - object: its own fields, nested;
 * - objects: a list of objects, in rows when they are few and flat;
 * - code: anything else, as text.
 */
export type FieldKind =
  | 'string'
  | 'secret'
  | 'integer'
  | 'number'
  | 'boolean'
  | 'enum'
  | 'multiselect'
  | 'list'
  | 'map'
  | 'object'
  | 'objects'
  | 'code'

export interface Field {
  key: string
  kind: FieldKind
  title: string
  required: boolean
  options: string[]
  unit?: Unit
  advanced: boolean
  when?: Record<string, string[]>
  minimum?: number
  maximum?: number
  // What a string must be.
  rule: Rule
  // An object's schema, or that of a list's objects, and its name among the $defs.
  schema?: JsonSchema
  def?: string
  // A map whose values are numbers.
  numeric?: boolean
  // A list of objects that fit a row each.
  rows?: boolean
}

const defName = (ref: string | undefined) => ref?.replace('#/$defs/', '')

const resolve = (schema: JsonSchema, root: JsonSchema): JsonSchema =>
  schema.$ref ? { ...root.$defs?.[defName(schema.$ref)!], ...schema } : schema

const isScalar = (schema: JsonSchema) =>
  !!schema.enum || ['string', 'integer', 'number', 'boolean'].includes(schema.type ?? '')

// Objects of a few scalars each fit a row, as a credit allowance does; more
// want a name and a place in the list, which rows do not show.
const fitsARow = (schema: JsonSchema, root: JsonSchema) => {
  const properties = Object.values(schema.properties ?? {})
  return properties.length <= 3 && properties.every((p) => isScalar(resolve(p, root)))
}

function shape(
  property: JsonSchema,
  root: JsonSchema,
): Pick<Field, 'kind' | 'schema' | 'def' | 'numeric' | 'rows'> {
  const resolved = resolve(property, root)
  if (resolved.enum?.every((option) => typeof option === 'string')) return { kind: 'enum' }
  switch (resolved.type) {
    case 'string':
      return { kind: resolved.format === 'password' ? 'secret' : 'string' }
    case 'integer':
    case 'number':
    case 'boolean':
      return { kind: resolved.type }
    case 'array': {
      const items = resolve(resolved.items ?? {}, root)
      if (items.type === 'string' && items.enum?.every((option) => typeof option === 'string'))
        return { kind: 'multiselect' }
      if (items.type === 'string' && !items.enum) return { kind: 'list' }
      if (items.properties) {
        const rows = fitsARow(items, root)
        return { kind: 'objects', schema: items, def: defName(resolved.items?.$ref), rows }
      }
      return { kind: 'code' }
    }
    case 'object': {
      if (resolved.properties)
        return { kind: 'object', schema: resolved, def: defName(property.$ref) }
      const values = resolved.additionalProperties
      if (typeof values === 'object' && !values.enum) {
        if (values.type === 'string') return { kind: 'map' }
        if (values.type === 'integer' || values.type === 'number')
          return { kind: 'map', numeric: true }
      }
      return { kind: 'code' }
    }
    default:
      return { kind: 'code' }
  }
}

// The fields of an object schema, in the order the backend declares them.
export function fields(schema: JsonSchema, root: JsonSchema = schema): Field[] {
  const properties = schema.properties ?? {}
  const order = schema['x-order'] ?? []
  const keys = [
    ...order.filter((key) => key in properties),
    ...Object.keys(properties).filter((key) => !order.includes(key)),
  ]
  return keys.map((key) => {
    const property = properties[key]!
    const resolved = resolve(property, root)
    const itemOptions =
      resolved.type === 'array' ? (resolve(resolved.items ?? {}, root).enum ?? []) : []
    return {
      key,
      ...shape(property, root),
      title: property.title ?? resolved.title ?? key,
      required: schema.required?.includes(key) ?? false,
      options: (resolved.enum ?? itemOptions) as string[],
      unit: property['x-unit'],
      advanced: property['x-advanced'] ?? false,
      when: property['x-when'],
      minimum: resolved.minimum,
      maximum: resolved.maximum,
      rule: {
        pattern: resolved.pattern,
        minLength: resolved.minLength,
        maxLength: resolved.maxLength,
      },
    }
  })
}

// Whether a field matters given its siblings' values, as its x-when says.
export const shown = (field: Field, values: Record<string, unknown>) =>
  !field.when ||
  Object.entries(field.when).every(([sibling, allowed]) =>
    allowed.includes(String(values[sibling] ?? '')),
  )

// What a new item of a list of objects holds: each field's empty value.
export function blank(schema: JsonSchema, root: JsonSchema): Record<string, unknown> {
  return Object.fromEntries(
    fields(schema, root).map((field) => {
      switch (field.kind) {
        case 'boolean':
          return [field.key, false]
        case 'integer':
        case 'number':
          return [field.key, field.minimum ?? 0]
        case 'enum':
          return [field.key, field.options[0] ?? '']
        case 'multiselect':
        case 'list':
        case 'objects':
          return [field.key, []]
        case 'map':
          return [field.key, {}]
        case 'object':
          return [field.key, blank(field.schema!, root)]
        default:
          return [field.key, '']
      }
    }),
  )
}

export const changes = (
  original: Record<string, unknown>,
  draft: Record<string, unknown>,
): Record<string, unknown> =>
  Object.fromEntries(
    Object.entries(draft).filter(
      ([key, value]) => JSON.stringify(value) !== JSON.stringify(original[key]),
    ),
  )

export const clone = <T>(value: T): T => JSON.parse(JSON.stringify(value))
