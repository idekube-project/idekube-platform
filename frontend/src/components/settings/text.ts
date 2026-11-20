import { useI18n } from 'vue-i18n'
import { plugins } from '@/plugins'

// The words of a field, as the page that shows a form knows them: its
// label, a hint when it needs one, and what its options are called. def
// names the type the field belongs to, for the fields of a nested object;
// none for the form's own.
export type FieldText = (
  key: string,
  def?: string,
) => { label: string; hint?: string; option?: (value: string) => string }

// A plugin's sections are named <plugin> or <plugin>_*.
export const ownerOf = (name: string) =>
  plugins.find((p) => name === p.name || name.startsWith(`${p.name}_`))

// The words of the settings, under settings in the messages: the
// platform's, or a plugin's among its own.
export function useSettingsText() {
  const { t, te } = useI18n()
  const word = (name: string, key: string) =>
    [`settings.${key}`, ownerOf(name) && `plugins.${ownerOf(name)!.name}.settings.${key}`].find(
      (k) => k && te(k),
    )
  const sectionTitle = ({ name, title }: { name: string; title: string }) => {
    const key = word(name, `sections.${name}`)
    return key ? t(key) : title
  }
  const fieldText =
    (name: () => string): FieldText =>
    (key, def) => {
      const path = `${name()}.${def ? `${def}.` : ''}${key}`
      const label = word(name(), `fields.${path}`)
      const hint = word(name(), `hints.${path}`)
      // An option's key: the empty one is "_".
      const option = (value: string) => {
        const found = word(name(), `options.${path}.${value || '_'}`)
        return found ? t(found) : value
      }
      return { label: label ? t(label) : key, hint: hint && t(hint), option }
    }
  return { sectionTitle, fieldText }
}
