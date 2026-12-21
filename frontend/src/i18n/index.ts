import { useStorage } from '@vueuse/core'
import { watch } from 'vue'
import { createI18n } from 'vue-i18n'
import { loadModuleMessages } from '@/modules'

export const LOCALES = { en: 'English', zh: '中文', fr: 'Français' } as const
export type Locale = keyof typeof LOCALES

const isLocale = (value: string): value is Locale => value in LOCALES
const resolveLocale = (value: string): Locale => (isLocale(value) ? value : 'en')

const detected =
  navigator.languages.map((language) => language.slice(0, 2).toLowerCase()).find(isLocale) ?? 'en'

export const locale = useStorage<Locale>('idekube.locale', detected, undefined, {
  writeDefaults: false,
  onError: () => {},
})

export const i18n = createI18n({
  legacy: false,
  locale: resolveLocale(locale.value),
  fallbackLocale: 'en',
  messages: {},
})

const coreLoaders: Record<Locale, () => Promise<Record<string, unknown>>> = {
  en: () => import('./en').then((m) => m.default),
  zh: () => import('./zh').then((m) => m.default),
  fr: () => import('./fr').then((m) => m.default),
}

const loaded = new Set<Locale>()
const loading = new Map<Locale, Promise<void>>()

async function ensureLocale(target: Locale): Promise<void> {
  if (loaded.has(target)) return
  let task = loading.get(target)
  if (!task) {
    task = (async () => {
      const [core, modules] = await Promise.all([coreLoaders[target](), loadModuleMessages(target)])
      // A module's messages live under modules.<name>; its errors and the phases
      // of what it runs join the platform's, which name them by code, and what it
      // has people told of the platform's notices, under its name.
      i18n.global.setLocaleMessage(target, core)
      for (const [name, own] of Object.entries(modules)) {
        i18n.global.mergeLocaleMessage(target, {
          modules: { [name]: own },
          errors: own.errors ?? {},
          phase: own.phase ?? {},
          notices: own.notices ? { [name]: own.notices } : {},
        })
      }
      loaded.add(target)
    })().finally(() => {
      loading.delete(target)
    })
    loading.set(target, task)
  }
  await task
}

let requestId = 0

/** Loads the requested locale (falling back to English on failure) and activates it. */
export async function loadLocale(value: string = locale.value): Promise<Locale> {
  const id = ++requestId
  const target = resolveLocale(value)
  let active: Locale = target
  try {
    await ensureLocale(target)
  } catch (err) {
    if (target === 'en') throw err
    active = 'en'
    await ensureLocale('en')
  }
  if (id === requestId) {
    i18n.global.locale.value = active
    document.documentElement.lang = active
    if (locale.value !== active) locale.value = active
  }
  return active
}

watch(locale, (next) => {
  void loadLocale(next)
})
