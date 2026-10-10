import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { defineConfig } from 'vitepress'
import { withMermaid } from 'vitepress-plugin-mermaid'
import { prdComments } from './comments/server'
import { prdMarkdown } from './markdown'
import { buildSidebar } from './sidebar'

const docsDir = path.resolve(fileURLToPath(new URL('.', import.meta.url)), '..')
const srcDir = path.join(docsDir, 'prd')
const commentsDir = path.join(srcDir, 'reviews', 'comments')

// Serve each README.md as its directory index. The directory is unchanged, so relative links still resolve.
function readmeRewrites(dir: string, rel = ''): Record<string, string> {
  const out: Record<string, string> = {}
  for (const e of fs.readdirSync(path.join(dir, rel), { withFileTypes: true })) {
    const r = rel ? `${rel}/${e.name}` : e.name
    if (e.isDirectory() && !e.name.startsWith('.') && e.name !== 'node_modules') {
      Object.assign(out, readmeRewrites(dir, r))
    } else if (e.name === 'README.md') {
      out[r] = r.replace(/README\.md$/, 'index.md')
    }
  }
  return out
}

const config = withMermaid(
  defineConfig({
    srcDir: 'prd',
    srcExclude: ['reviews/comments/**'],
    rewrites: readmeRewrites(srcDir),
    lang: 'zh-CN',
    title: 'IDEKube Platform PRD',
    description: 'IDEKube Platform 分层 PRD 与设计文档（本地浏览）',
    cleanUrls: true,

    markdown: {
      config: prdMarkdown
    },

    themeConfig: {
      sidebar: buildSidebar(srcDir),
      outline: { level: [2, 3], label: '本页目录' },
      docFooter: { prev: '上一篇', next: '下一篇' },
      darkModeSwitchLabel: '外观',
      sidebarMenuLabel: '目录',
      returnToTopLabel: '回到顶部',
      search: {
        provider: 'local',
        options: {
          miniSearch: {
            options: {
              // The default tokenizer treats a whole Chinese sentence as one token.
              // Serialized to the client, so it must not capture outer variables.
              tokenize: (text: string) =>
                Array.from(new Intl.Segmenter('zh', { granularity: 'word' }).segment(text))
                  .filter((s) => s.isWordLike)
                  .map((s) => s.segment)
            },
            // ICU splits many terms into single characters (配额 → 配 + 额); OR would match either.
            searchOptions: { combineWith: 'AND' }
          }
        }
      }
    },

    vite: {
      server: { watch: { ignored: [`${commentsDir}/**`] } },
      plugins: [prdComments({ srcDir, commentsDir })]
    }
  })
)

// vitepress-plugin-mermaid pre-bundles a hand-picked list of mermaid's CJS deps that is stale for
// mermaid 11 (e.g. fastdom is missing) and unresolvable under pnpm. Pre-bundle mermaid as a whole.
config.vite!.optimizeDeps!.include = ['mermaid']

export default config
