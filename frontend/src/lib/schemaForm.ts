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
  $ref?: string
  $defs?: Record<string, JsonSchema>
}

export type FieldKind =
  'string' | 'secret' | 'integer' | 'number' | 'boolean' | 'enum' | 'list' | 'map' | 'json'

export interface Field {
  key: string
  kind: FieldKind
  title: string
  description: string
  required: boolean
  options: string[]
}

const resolve = (schema: JsonSchema, root: JsonSchema): JsonSchema =>
  schema.$ref ? { ...root.$defs?.[schema.$ref.replace('#/$defs/', '')], ...schema } : schema

const isPlainString = (schema: JsonSchema | boolean | undefined, root: JsonSchema) => {
  if (typeof schema !== 'object') return false
  const resolved = resolve(schema, root)
  return resolved.type === 'string' && !resolved.enum
}

export function fieldKind(schema: JsonSchema, root: JsonSchema = schema): FieldKind {
  const resolved = resolve(schema, root)
  if (resolved.enum?.every((option) => typeof option === 'string')) return 'enum'
  switch (resolved.type) {
    case 'string':
      return resolved.format === 'password' ? 'secret' : 'string'
    case 'integer':
    case 'number':
    case 'boolean':
      return resolved.type
    case 'array':
      return isPlainString(resolved.items, root) ? 'list' : 'json'
    case 'object':
      return !resolved.properties && isPlainString(resolved.additionalProperties, root)
        ? 'map'
        : 'json'
    default:
      return 'json'
  }
}

export const fields = (schema: JsonSchema): Field[] =>
  Object.entries(schema.properties ?? {}).map(([key, property]) => {
    const resolved = resolve(property, schema)
    return {
      key,
      kind: fieldKind(property, schema),
      title: property.title ?? resolved.title ?? key,
      description: property.description ?? '',
      required: schema.required?.includes(key) ?? false,
      options: (resolved.enum ?? []) as string[],
    }
  })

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
