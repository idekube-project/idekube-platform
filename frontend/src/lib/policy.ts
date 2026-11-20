import { allowancePeriodValues, limitPeriodValues } from '@/api/schema'
import type { JsonSchema } from './schemaForm'

// A credit policy's form, for those who manage a team without reading
// the settings, whose billing section has the same schema.
const periodic = (periods: readonly string[]): JsonSchema => ({
  type: 'object',
  properties: {
    period: { type: 'string', enum: [...periods] },
    credits: { type: 'number', minimum: 0 },
  },
  'x-order': ['period', 'credits'],
})

export const policySchema: JsonSchema = {
  type: 'object',
  properties: {
    allowances: { type: 'array', items: { $ref: '#/$defs/Allowance' } },
    limits: { type: 'array', items: { $ref: '#/$defs/Limit' } },
  },
  'x-order': ['allowances', 'limits'],
  $defs: { Allowance: periodic(allowancePeriodValues), Limit: periodic(limitPeriodValues) },
}
