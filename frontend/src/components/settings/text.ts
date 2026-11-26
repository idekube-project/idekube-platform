import { useI18n } from 'vue-i18n'
import { modules } from '@/modules'

// The words of a field, as the page that shows a form knows them: its
// label, a hint when it needs one, and what its options are called. def
// names the type the field belongs to, for the fields of a nested object;
// none for the form's own.
export type FieldText = (
  key: string,
  def?: string,
) => { label: string; hint?: string; option?: (value: string) => string }

// A module's sections are named <module> or <module>_*.
export const ownerOf = (name: string) =>
  modules.find((p) => name === p.name || name.startsWith(`${p.name}_`))

// The words of the settings, under settings in the messages: the
// platform's, or a module's among its own. A hint may name {console}, where
// people reach the console, e.g. for a callback to register elsewhere: the
// external URL when it is known, else the address it is shown at.
export function useSettingsText(externalURL: () => string | undefined = () => undefined) {
  const { t, te } = useI18n()
  const word = (name: string, key: string) =>
    [`settings.${key}`, ownerOf(name) && `modules.${ownerOf(name)!.name}.settings.${key}`].find(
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
      // An option's key: the empty one is "_". Falls back to notice/module kind
      // labels when an option names a notification kind.
      const option = (value: string) => {
        const found = word(name(), `options.${path}.${value || '_'}`)
        if (found) return t(found)
        if (value.includes('.') && te(`notices.${value}.label`)) return t(`notices.${value}.label`)
        const owner = ownerOf(name())
        if (owner && value && te(`modules.${owner.name}.kinds.${value}.label`))
          return t(`modules.${owner.name}.kinds.${value}.label`)
        return value
      }
      const console = (externalURL() || window.location.origin).replace(/\/+$/, '')
      return { label: label ? t(label) : key, hint: hint && t(hint, { console }), option }
    }
  return { sectionTitle, fieldText }
}
