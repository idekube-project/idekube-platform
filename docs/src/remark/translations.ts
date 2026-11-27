import { existsSync } from 'node:fs'
import { dirname, join, relative, resolve } from 'node:path'

// A page is written in English under docs/ and may be translated, at the same
// path, under i18n/<locale>/docusaurus-plugin-content-docs/current/; the
// pages of a language are its translations and the English pages of the
// others. Their links say where the English pages are, as Docusaurus finds a
// page only beside the one that links it: in each language a link leads to
// the page shown in it, and a translated page shows the pictures of its
// language where shots took them, the English ones until then.
type Node = { type: string; url?: string; children?: Node[] }

const translated = /^(.*)\/i18n\/([^/]+)\/docusaurus-plugin-content-docs\/current\/(.*)$/
const local = /^(?![a-z][a-z0-9+.-]*:|\/|#)/i

export default function translations() {
  return (tree: Node, file: { path: string }) => {
    const [, site, own, page] = file.path.match(translated) ?? []
    const locale = own ?? process.env.DOCUSAURUS_CURRENT_LOCALE
    if (!locale || locale === 'en') return
    // The English page, which says where its links and pictures are.
    const english = page ? join(site!, 'docs', page) : file.path
    const root = site ?? english.slice(0, english.lastIndexOf('/docs/'))
    const docs = join(root, 'docs')
    const ours = join(root, 'i18n', locale, 'docusaurus-plugin-content-docs', 'current')
    const visit = (node: Node) => {
      if (node.url && local.test(node.url)) {
        const [path = '', hash = ''] = node.url.split(/(?=#)/)
        const target = resolve(dirname(english), path)
        if ((node.type === 'link' || node.type === 'definition') && /\.mdx?$/.test(path)) {
          const theirs = join(ours, relative(docs, target))
          node.url = `@site/${relative(root, existsSync(theirs) ? theirs : target)}${hash}`
        } else if (node.type === 'image' && page && !existsSync(resolve(dirname(file.path), path))) {
          node.url = relative(dirname(file.path), target)
        }
      }
      node.children?.forEach(visit)
    }
    visit(tree)
  }
}
