import type { ModuleDefinition } from './types'

const found = (files: Record<string, ModuleDefinition>, plugin: boolean) =>
  Object.keys(files)
    .sort()
    .map((path) => ({ ...files[path]!, plugin }))

/**
 * The UI of what is built on the platform, found by its place: a module of
 * the platform in a directory here, a plugin in one of src/plugins, shown
 * while it is on.
 */
export const modules: (ModuleDefinition & { plugin: boolean })[] = [
  ...found(
    import.meta.glob<ModuleDefinition>('./*/index.ts', { eager: true, import: 'default' }),
    false,
  ),
  ...found(
    import.meta.glob<ModuleDefinition>('../plugins/*/index.ts', { eager: true, import: 'default' }),
    true,
  ),
]

export type ModuleMessages = Record<string, unknown> & {
  errors?: Record<string, unknown>
  phase?: Record<string, unknown>
  notices?: Record<string, unknown>
}

const messageLoaders = import.meta.glob<ModuleMessages>(
  ['./*/messages/*.ts', '../plugins/*/messages/*.ts'],
  { import: 'default' },
)

/** Loads only the active locale's messages across all modules and plugins. */
export async function loadModuleMessages(locale: string): Promise<Record<string, ModuleMessages>> {
  const entries = await Promise.all(
    Object.entries(messageLoaders).flatMap(([path, load]) => {
      const match = path.match(/\/([^/]+)\/messages\/(\w+)\.ts$/)
      if (!match || match[2] !== locale) return []
      return [load().then((own) => [match[1]!, own] as const)]
    }),
  )
  return Object.fromEntries(entries)
}
