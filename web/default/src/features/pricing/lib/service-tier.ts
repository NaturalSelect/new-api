import * as z from 'zod'

const multiplier = z.number().positive()
const components = z.strictObject({
  input: multiplier,
  output: multiplier.optional(),
  cache_read: multiplier.optional(),
  cache_write: multiplier.optional(),
})

export const serviceTierRateSchema = z.union([multiplier, components])
export type ServiceTierRate = z.infer<typeof serviceTierRateSchema>
export type ServiceTierRates = Record<string, Record<string, ServiceTierRate>>
export type ServiceTierComponents = Required<z.infer<typeof components>>

export function tierComponents(rate: ServiceTierRate): ServiceTierComponents {
  const { input, output, cache_read, cache_write } =
    typeof rate === 'number' ? { input: rate } : rate
  return {
    input,
    output: output ?? input,
    cache_read: cache_read ?? input,
    cache_write: cache_write ?? input,
  }
}

export function formatServiceTierRate(
  rate: ServiceTierRate,
  t: (key: string) => string
) {
  if (typeof rate === 'number') return `${rate}×`
  const { input, output, cache_read, cache_write } = tierComponents(rate)
  return [
    `${t('Input')} ${input}×`,
    `${t('Output')} ${output}×`,
    `${t('Cache Read')} ${cache_read}×`,
    `${t('Cache Write')} ${cache_write}×`,
  ].join(' · ')
}
