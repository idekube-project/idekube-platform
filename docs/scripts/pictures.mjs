// Every picture under docs/**/img is shown by a page, and every shot of
// e2e/shots takes a picture that is there: a picture no page shows is left
// behind, and a shot whose picture was never taken was never run.
import { readdirSync, readFileSync } from 'node:fs'
import { dirname, join, relative, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const site = resolve(dirname(fileURLToPath(import.meta.url)), '..')
const docs = join(site, 'docs')
const shots = join(site, '..', 'e2e', 'shots')

const files = (dir) =>
  readdirSync(dir, { recursive: true, withFileTypes: true })
    .filter((entry) => entry.isFile())
    .map((entry) => join(entry.parentPath, entry.name))

const pictures = files(docs)
  .filter((file) => /\/img\/[^/]+\.(png|jpe?g|gif|webp|svg)$/.test(file))
  .map((file) => relative(docs, file))

const shown = new Set(
  files(docs)
    .filter((file) => /\.mdx?$/.test(file))
    .flatMap((page) =>
      [...readFileSync(page, 'utf8').matchAll(/!\[[^\]]*\]\(([^)\s]+)/g)].map(([, src]) =>
        relative(docs, resolve(dirname(page), src)),
      ),
    ),
)

const taken = files(shots)
  .filter((file) => file.endsWith('.shot.ts'))
  .flatMap((file) => [...readFileSync(file, 'utf8').matchAll(/\bshot\(\s*'([^']+)'/g)].map(([, path]) => path))

const problems = [
  ...pictures.filter((picture) => !shown.has(picture)).map((picture) => `docs/docs/${picture} is shown by no page`),
  ...taken
    .filter((path) => !pictures.includes(path))
    .map((path) => `e2e/shots takes ${path}, which is not in docs/docs: run make docs.shots`),
]

if (problems.length) {
  console.error(problems.join('\n'))
  process.exit(1)
}
