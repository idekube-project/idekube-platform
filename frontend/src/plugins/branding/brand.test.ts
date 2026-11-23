import { expect, test } from 'vitest'
import { foreground, lightened } from './brand'

test('text on the brand’s colour stands out', () => {
  expect(foreground('#26707f')).toBe('#ffffff')
  expect(foreground('#7c3aed')).toBe('#ffffff')
  expect(foreground('#4fb3c4')).toBe('#111315')
  expect(foreground(lightened('#7c3aed'))).toBe('#111315')
  expect(foreground('#ffeb3b')).toBe('#111315')
})

test('the dark theme’s colour is the light one, lightened', () => {
  expect(lightened('#000000')).toBe('#666666')
  expect(lightened('#7c3aed')).toBe('#b089f4')
})
