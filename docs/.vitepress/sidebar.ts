import fs from 'node:fs'
import path from 'node:path'
import type { DefaultTheme } from 'vitepress'

// Top-level directories carry their order in the name (00-…06-, reviews). Inside them, order
// follows the link order of the root README (the documented reading order), then the name.

const EXCLUDE_DIRS = new Set(['comments'])

function readTitle(file: string): string {
  const m = fs.readFileSync(file, 'utf8').match(/^#\s+(.+)$/m)
  return m ? m[1].trim() : path.basename(file, '.md')
}

function toLink(rel: string): string {
  return '/' + rel.replace(/(^|\/)README\.md$/, '$1').replace(/\.md$/, '')
}

function readingOrder(srcDir: string): Map<string, number> {
  const order = new Map<string, number>()
  const text = fs.readFileSync(path.join(srcDir, 'README.md'), 'utf8')
  for (const m of text.matchAll(/\]\(([^)#\s]+)/g)) {
    let target = path.posix.normalize(m[1])
    if (target.endsWith('/')) target += 'README.md'
    if (!order.has(target)) order.set(target, order.size)
  }
  return order
}

export function buildSidebar(srcDir: string): DefaultTheme.SidebarItem[] {
  const order = readingOrder(srcDir)
  const rank = (rel: string) => order.get(rel) ?? Number.MAX_SAFE_INTEGER

  const dirRank = (relDir: string): number => {
    let best = Number.MAX_SAFE_INTEGER
    for (const [rel, i] of order) if (rel.startsWith(relDir + '/')) best = Math.min(best, i)
    return best
  }

  const walk = (relDir: string): DefaultTheme.SidebarItem[] => {
    const entries = fs.readdirSync(path.join(srcDir, relDir), { withFileTypes: true })
    const items: { key: [number, string]; item: DefaultTheme.SidebarItem }[] = []

    for (const e of entries) {
      const rel = relDir ? `${relDir}/${e.name}` : e.name
      if (e.isDirectory()) {
        if (e.name.startsWith('.') || EXCLUDE_DIRS.has(e.name)) continue
        const readme = `${rel}/README.md`
        const hasReadme = fs.existsSync(path.join(srcDir, readme))
        items.push({
          key: [relDir ? dirRank(rel) : 0, e.name],
          item: {
            text: hasReadme ? readTitle(path.join(srcDir, readme)) : e.name,
            link: hasReadme ? toLink(readme) : undefined,
            collapsed: relDir !== '',
            items: walk(rel)
          }
        })
      } else if (e.name.endsWith('.md') && !(e.name === 'README.md')) {
        items.push({
          key: [rank(rel), e.name],
          item: { text: readTitle(path.join(srcDir, rel)), link: toLink(rel) }
        })
      }
    }

    return items
      .sort((a, b) => a.key[0] - b.key[0] || a.key[1].localeCompare(b.key[1]))
      .map((x) => x.item)
  }

  return [{ text: readTitle(path.join(srcDir, 'README.md')), link: '/' }, ...walk('')]
}
