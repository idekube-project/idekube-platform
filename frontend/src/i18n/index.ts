import { useStorage } from '@vueuse/core'
import { watchEffect } from 'vue'
import { createI18n } from 'vue-i18n'
import en from './en'
import fr from './fr'
import zh from './zh'

export const LOCALES = { en: 'English', zh: '中文', fr: 'Français' } as const
export type Locale = keyof typeof LOCALES

const isLocale = (value: string): value is Locale => value in LOCALES

const detected =
  navigator.languages.map((language) => language.slice(0, 2).toLowerCase()).find(isLocale) ?? 'en'

export const locale = useStorage<Locale>('idekube.locale', detected, localStorage, {
  writeDefaults: false,
})

export const i18n = createI18n({
  legacy: false,
  locale: locale.value,
  fallbackLocale: 'en',
  messages: { en, zh, fr },
})

watchEffect(() => {
  i18n.global.locale.value = locale.value
  document.documentElement.lang = locale.value
})
