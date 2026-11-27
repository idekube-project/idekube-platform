// @vitest-environment jsdom
import { dirname, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'
import { errorCodes, errorFamilies } from '@/api/errorCodes'
import { auditActionValues, notificationKindValues } from '@/api/schema'
import { modules as definitions } from '@/modules'
import en from './en'
import fr from './fr'
import zh from './zh'

const backendPath = (rel: string) =>
  resolve(dirname(fileURLToPath(import.meta.url)), '../../../backend', rel)

type Messages = Record<string, unknown>

const keys = (messages: object, prefix = ''): string[] =>
  Object.entries(messages).flatMap(([key, value]) =>
    typeof value === 'string' ? [prefix + key] : keys(value as object, `${prefix}${key}.`),
  )

const moduleMessages = import.meta.glob<Messages>(
  ['../modules/*/messages/*.ts', '../plugins/*/messages/*.ts'],
  { eager: true, import: 'default' },
)
const modules: Record<string, Record<string, Messages>> = {}
for (const [path, messages] of Object.entries(moduleMessages)) {
  const [, name, locale] = path.match(/\/([^/]+)\/messages\/(\w+)\.ts$/)!
  ;(modules[name!] ??= {})[locale!] = messages
}

test('every locale translates every message, the modules’ too', () => {
  const sorted = (messages: object) => keys(messages).sort()
  expect(sorted(zh)).toEqual(sorted(en))
  expect(sorted(fr)).toEqual(sorted(en))
  for (const [name, locales] of Object.entries(modules)) {
    expect(sorted(locales.zh!), name).toEqual(sorted(locales.en!))
    expect(sorted(locales.fr!), name).toEqual(sorted(locales.en!))
  }
})

// Every message parses cleanly under vue-i18n (catches unescaped '@', broken
// braces, etc. that only throw at render time).
test('every message has valid vue-i18n syntax', async () => {
  const { createI18n } = await import('vue-i18n')
  const errors: string[] = []
  for (const [locale, messages] of Object.entries({ en, zh, fr })) {
    const i18n = createI18n({
      legacy: false,
      locale,
      messages: {
        [locale]: {
          ...messages,
          modules: Object.fromEntries(Object.entries(modules).map(([n, l]) => [n, l[locale]])),
        },
      },
      missingWarn: false,
      fallbackWarn: false,
      warnHtmlMessage: false,
    })
    for (const key of keys(i18n.global.getLocaleMessage(locale))) {
      try {
        i18n.global.t(key)
      } catch (err) {
        errors.push(`${locale}:${key}: ${err instanceof Error ? err.message : String(err)}`)
      }
    }
  }
  expect(errors).toEqual([])
})

// What the sources ask for by a literal key exists. Keys built at run time
// are not seen here.
test('every message the sources name exists', () => {
  const known = new Set(
    keys({
      ...en,
      modules: Object.fromEntries(Object.entries(modules).map(([n, l]) => [n, l.en])),
    }),
  )
  const sources = import.meta.glob<string>(['../**/*.vue', '../**/*.ts', '!../**/*.test.ts'], {
    eager: true,
    query: '?raw',
    import: 'default',
  })
  const missing: string[] = []
  for (const [path, source] of Object.entries(sources)) {
    for (const [, key] of source.matchAll(/\bt\(\s*'([\w.]+)'/g)) {
      if (!known.has(key!)) missing.push(`${path}: ${key}`)
    }
  }
  expect(missing).toEqual([])
})

// Every page in the sidebar is named, a module's among its messages.
test('every page in the sidebar has a label', () => {
  const missing = definitions.flatMap(({ name, routes }) =>
    (routes ?? [])
      .filter((route) => route.meta?.menu)
      .map((route) => `modules.${name}.nav.${String(route.name)}`)
      .filter((key) => {
        const nav = (modules[key.split('.')[1]!]?.en?.nav ?? {}) as Messages
        return typeof nav[key.split('.')[3]!] !== 'string'
      }),
  )
  expect(missing).toEqual([])
})

// Every error code the API may answer with is told in the reader's
// language; a module's may be among its own messages.
test('every error code has a message', () => {
  const errors = keys({
    ...(en.errors as object),
    ...Object.fromEntries(
      Object.values(modules).flatMap((locales) =>
        Object.entries((locales.en?.errors as object) ?? {}),
      ),
    ),
  })
  const untold = errorCodes.filter((code) => !errors.includes(code))
  const families = errorFamilies.filter((prefix) => !errors.some((key) => key.startsWith(prefix)))
  expect([...untold, ...families]).toEqual([])
})

// Every action the modules declare they audit has a label; a module's may be
// among its own messages, under audit.<verb>.
test('every audit action has a label', () => {
  const labels = new Set([
    ...keys(en.audit.actions),
    ...Object.entries(modules).flatMap(([name, locales]) =>
      keys((locales.en?.audit as object) ?? {}).map((verb) => `${name}.${verb}`),
    ),
  ])
  expect(auditActionValues.filter((action) => !labels.has(action))).toEqual([])
})

// Every settings section, each of its fields and those of the types nested
// in it, has a label: the platform's in its messages, a module's in its own
// under settings. The sections are those the backend's tests describe; a
// section a module's own page edits needs only its fields'.
test('every setting has a label', async () => {
  const { readFile, readdir } = await import('node:fs/promises')
  type Schema = { properties?: Record<string, unknown>; $defs?: Record<string, Schema> }
  const golden = backendPath('tests/testdata/settings')
  const described = (await Promise.all(
    (await readdir(golden)).map(async (file) =>
      JSON.parse(await readFile(`${golden}/${file}`, 'utf8')),
    ),
  )) as { name: string; schema: Schema }[]
  const labels = new Set([
    ...keys({ sections: en.settings.sections, fields: en.settings.fields }),
    ...Object.values(modules).flatMap((locales) => keys((locales.en?.settings as object) ?? {})),
  ])
  const ownPage = definitions.filter(({ settings }) => settings?.page).map(({ name }) => name)
  const unlabelled = described
    .filter(({ name }) => name !== 'plugins')
    .flatMap(({ name, schema }) => [
      `sections.${name}`,
      ...Object.keys(schema.properties ?? {}).map((field) => `fields.${name}.${field}`),
      ...(ownPage.includes(name) ? [] : Object.entries(schema.$defs ?? {})).flatMap(([def, type]) =>
        Object.keys(type.properties ?? {}).map((field) => `fields.${name}.${def}.${field}`),
      ),
    ])
    .filter((key) => !labels.has(key))
  expect(unlabelled).toEqual([])
})

// Every kind of notification a module declares is worded where the module's
// messages are, under notices: its label among the preferences, and what a
// notification of it says. The notification module words its own.
test('every kind of notification is worded', () => {
  const worded = new Set([
    ...keys({ notices: en.notices }),
    ...Object.entries(modules).flatMap(([name, locales]) =>
      keys({ notices: { [name]: (locales.en?.notices as object) ?? {} } }),
    ),
  ])
  const unworded = notificationKindValues
    .filter((kind) => kind.includes('.'))
    .flatMap((kind) => ['label', 'title', 'body'].map((part) => `notices.${kind}.${part}`))
    .filter((key) => !worded.has(key))
  expect(unworded).toEqual([])
})

// Every pattern the API's schemas and its settings ask strings to match is a
// form the forms tell in words, as they check it while one types.
test('every pattern is worded', async () => {
  const { readFile, readdir } = await import('node:fs/promises')
  const { forms } = await import('@/lib/rules')
  const patterns = new Set<string>()
  const walk = (value: unknown): void => {
    if (Array.isArray(value)) value.forEach(walk)
    else if (value && typeof value === 'object')
      for (const [key, inner] of Object.entries(value))
        if (key === 'pattern' && typeof inner === 'string') patterns.add(inner)
        else walk(inner)
  }
  walk(JSON.parse(await readFile(backendPath('openapi.json'), 'utf8')))
  const golden = backendPath('tests/testdata/settings')
  for (const file of await readdir(golden))
    walk(JSON.parse(await readFile(`${golden}/${file}`, 'utf8')))
  expect([...patterns].filter((pattern) => !forms[pattern])).toEqual([])
  const words = new Set(keys({ rules: en.form.rules }))
  expect(Object.values(forms).filter((form) => !words.has(`rules.${form}`))).toEqual([])
})

describe('loadLocale', () => {
  beforeEach(() => {
    localStorage.clear()
    document.documentElement.lang = ''
    vi.resetModules()
  })

  afterEach(() => {
    vi.doUnmock('./fr')
    localStorage.clear()
    document.documentElement.lang = ''
    vi.resetModules()
  })

  test('loads only the active locale and merges module messages on demand', async () => {
    const [sampleModule, sampleLocales] = Object.entries(modules)[0]!
    const sampleKey = `modules.${sampleModule}.${keys(sampleLocales.en!)[0]!}`

    const { i18n, loadLocale, locale } = await import('./index')
    expect(i18n.global.availableLocales).toEqual([])

    expect(await loadLocale('zh')).toBe('zh')
    expect(i18n.global.locale.value).toBe('zh')
    expect(locale.value).toBe('zh')
    expect(document.documentElement.lang).toBe('zh')
    expect(i18n.global.availableLocales).toEqual(['zh'])
    expect(i18n.global.t('common.save')).toBe(zh.common.save)
    expect(i18n.global.te(sampleKey)).toBe(true)

    expect(await loadLocale('fr')).toBe('fr')
    expect(i18n.global.locale.value).toBe('fr')
    expect([...i18n.global.availableLocales].sort()).toEqual(['fr', 'zh'])
    expect(i18n.global.t('common.save')).toBe(fr.common.save)
  })

  test('falls back to English when loading a locale fails', async () => {
    vi.doMock('./fr', () => {
      throw new Error('chunk failed')
    })
    const { i18n, loadLocale, locale } = await import('./index')
    expect(await loadLocale('fr')).toBe('en')
    expect(i18n.global.locale.value).toBe('en')
    expect(locale.value).toBe('en')
    expect(i18n.global.t('common.save')).toBe(en.common.save)
  })
})
