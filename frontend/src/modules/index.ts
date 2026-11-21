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
