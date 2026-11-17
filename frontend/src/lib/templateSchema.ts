import type { JsonSchema } from './schemaForm'

const strings = { type: 'array', items: { type: 'string' } }

export const TEMPLATE_SCHEMA: JsonSchema = {
  required: ['image'],
  properties: {
    image: { type: 'string' },
    port: { type: 'integer' },
    home: { type: 'string' },
    public_paths: strings,
    env: { type: 'object', additionalProperties: { type: 'string' } },
    command: strings,
    args: strings,
    gpu_resource: { type: 'string' },
    runtime_class: { type: 'string' },
  },
}
