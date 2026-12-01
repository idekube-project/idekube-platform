// The pictures the pages show, which e2e/shots takes, and the check run
// before every build: every picture is shown by a page of its language, every
// shot takes an English picture that is there, and every picture the
// repository's README shows is there. A picture no page shows is left behind,
// and a shot whose picture was never taken was never run. A translated page
// shows the English picture until its own is taken (src/remark/translations.ts).
import { existsSync, readdirSync, readFileSync } from 'node:fs'
import { dirname, join, relative, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const site = resolve(dirname(fileURLToPath(import.meta.url)), '..')

// The languages of the site: English, and those under i18n/.
export const locales = ['en', ...readdirSync(join(site, 'i18n'))]

// The pages of a language and their pictures: docs/ for English, and where
// Docusaurus looks for the translations of the others.
export const tree = (locale) =>
  locale === 'en' ? join(site, 'docs') : join(site, 'i18n', locale, 'docusaurus-plugin-content-docs', 'current')

const files = (dir) =>
  existsSync(dir)
    ? readdirSync(dir, { recursive: true, withFileTypes: true })
        .filter((entry) => entry.isFile())
        .map((entry) => join(entry.parentPath, entry.name))
    : []

const pictures = (locale) =>
  files(tree(locale))
    .filter((file) => /\/img\/[^/]+\.(png|jpe?g|gif|webp|svg)$/.test(file))
    .map((file) => relative(tree(locale), file))

// shown is what the pages of a language show, by path in its tree.
export const shown = (locale) =>
  new Set(
    files(tree(locale))
      .filter((file) => /\.mdx?$/.test(file))
      .flatMap((page) =>
        [...readFileSync(page, 'utf8').matchAll(/!\[[^\]]*\]\(([^)\s]+)/g)].map(([, src]) =>
          relative(tree(locale), resolve(dirname(page), src)),
        ),
      ),
  )

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  const shots = join(site, '..', 'e2e', 'shots')
  const taken = files(shots)
    .filter((file) => file.endsWith('.shot.ts'))
    .flatMap((file) => [...readFileSync(file, 'utf8').matchAll(/\bshot\(\s*'([^']+)'/g)].map(([, path]) => path))
  const english = pictures('en')
  const root = join(site, '..')
  const readme = [...readFileSync(join(root, 'README.md'), 'utf8').matchAll(/!\[[^\]]*\]\(([^)\s]+)|<img src="([^"]+)"/g)]
    .map(([, markdown, html]) => markdown ?? html)
    .filter((src) => !/^[a-z]+:/.test(src))
  const problems = [
    ...locales.flatMap((locale) => {
      const seen = shown(locale)
      return pictures(locale)
        .filter((picture) => !seen.has(picture))
        .map((picture) => `${relative(join(site, '..'), join(tree(locale), picture))} is shown by no page`)
    }),
    ...taken
      .filter((path) => !english.includes(path))
      .map((path) => `e2e/shots takes ${path}, which is not in docs/docs: run make docs.shots`),
    ...readme.filter((src) => !existsSync(join(root, src))).map((src) => `README.md shows ${src}, which is not there`),
  ]
  if (problems.length) {
    console.error(problems.join('\n'))
    process.exit(1)
  }
}
