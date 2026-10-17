import type MarkdownIt from 'markdown-it'
import type Token from 'markdown-it/lib/token.mjs'

// Placeholders such as `<MOD>` would otherwise reach the Vue compiler as unclosed components.
const ALLOWED_TAGS = new Set(
  ('a abbr b br code del details div em hr i img kbd mark p pre s small span strong ' +
    'sub summary sup table tbody td th thead tr u ul ol li')
    .split(' ')
)
const TAG_RE = /^<\/?([A-Za-z][A-Za-z0-9-]*)/

function isAllowedHtml(content: string): boolean {
  if (content.startsWith('<!--')) return true
  const m = content.match(TAG_RE)
  return !!m && ALLOWED_TAGS.has(m[1])
}

// Source line numbers let comments point back into the Markdown file.
const LINE_TOKENS = new Set([
  'paragraph_open',
  'heading_open',
  'list_item_open',
  'blockquote_open',
  'table_open',
  'tr_open',
  'hr'
])

const OQ_ID_RE = /^OQ-\d+$/
const OQ_STATUS_HEADER = '状态'

// Links must follow the README.md → index.md rewrite in config.mts.
const README_RE = /^((?:[^:/?#]+\/)*)README\.md(?=$|[?#])/

export function prdMarkdown(md: MarkdownIt) {
  md.core.ruler.push('prd_source', (state) => {
    for (const token of state.tokens) {
      if (token.map && LINE_TOKENS.has(token.type)) {
        token.attrSet('data-line', String(token.map[0] + 1))
      }
      if (token.type === 'html_block' && !isAllowedHtml(token.content.trimStart())) {
        token.type = 'paragraph_text'
      }
      for (const child of token.children ?? []) {
        if (child.type === 'html_inline' && !isAllowedHtml(child.content)) {
          child.type = 'text'
        }
        if (child.type === 'link_open') {
          const href = child.attrGet('href')
          if (href && README_RE.test(href)) child.attrSet('href', href.replace(README_RE, '$1index.md'))
        }
      }
    }
  })

  // Open-question rows whose status is no longer open are dimmed so the remaining ones stand out.
  md.core.ruler.push('prd_oq_status', (state) => {
    const tokens = state.tokens
    let statusCol = -1
    let row: { open: Token; cells: string[] } | null = null
    for (const token of tokens) {
      if (token.type === 'table_open') statusCol = -1
      else if (token.type === 'tr_open') row = { open: token, cells: [] }
      else if (row && token.type === 'inline') row.cells.push(token.content.trim())
      else if (row && token.type === 'tr_close') {
        const { open, cells } = row
        if (cells[0] === 'ID') statusCol = cells.indexOf(OQ_STATUS_HEADER)
        else if (statusCol >= 0 && OQ_ID_RE.test(cells[0] ?? '') && !cells[statusCol]?.startsWith('open')) {
          open.attrJoin('class', 'prd-oq-closed')
        }
        row = null
      }
    }
  })

  md.renderer.rules.paragraph_text = (tokens, idx) =>
    `<p>${md.utils.escapeHtml(tokens[idx].content)}</p>\n`

  // VitePress and the mermaid plugin render fences themselves and ignore token attrs.
  const fence = md.renderer.rules.fence!
  md.renderer.rules.fence = (tokens, idx, options, env, self) => {
    const out = fence(tokens, idx, options, env, self)
    const map = tokens[idx].map
    if (!map) return out
    const line = map[0] + 1
    return /^\s*<(div|pre)\b/.test(out)
      ? out.replace(/^(\s*<(?:div|pre))\b/, `$1 data-line="${line}"`)
      : `<div data-line="${line}">${out}</div>`
  }
}
