<script setup lang="ts">
import { Languages, Monitor, Moon, Sun } from 'lucide-vue-next'
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import IconButton from '@/components/common/IconButton.vue'
import ActionMenu from '@/components/common/ActionMenu.vue'
import { theme, THEMES } from '@/composables/theme'
import { locale, LOCALES, type Locale } from '@/i18n'

const { t } = useI18n()
const icons = { system: Monitor, light: Sun, dark: Moon }

const themeItems = computed(() =>
  THEMES.map((value) => ({
    label: t(`theme.${value}`),
    icon: icons[value],
    checked: theme.value === value,
    select: () => (theme.value = value),
  })),
)
const localeItems = (Object.keys(LOCALES) as Locale[]).map((value) => ({
  label: LOCALES[value],
  get checked() {
    return locale.value === value
  },
  select: () => (locale.value = value),
}))
</script>

<template>
  <div class="flex items-center gap-0.5">
    <ActionMenu :items="themeItems">
      <IconButton :label="t('theme.label')"><component :is="icons[theme]" /></IconButton>
    </ActionMenu>
    <ActionMenu :items="localeItems">
      <IconButton :label="t('common.language')"><Languages /></IconButton>
    </ActionMenu>
  </div>
</template>
