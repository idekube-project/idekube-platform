import { execFileSync } from 'node:child_process'
import { randomBytes } from 'node:crypto'
import fs from 'node:fs/promises'
import { existsSync, statSync } from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import type { IncomingMessage, ServerResponse } from 'node:http'
import type { Plugin } from 'vite'
import type { Comment, CommentFile, Anchor } from './types'

// Dev-server comment API, stored as <commentsDir>/<page>.json:
//   GET    ?page=<rel.md>                            → CommentFile
//   POST   ?page=           { anchor?, body }        → Comment
//   PATCH  /<id>?page=      { body?, status?, reply? } → Comment
//   DELETE /<id>?page=                               → { ok: true }

export const API_BASE = '/__prd_comments'
const MAX_BODY = 64 * 1024

interface Options {
  srcDir: string
  commentsDir: string
}

class HttpError extends Error {
  constructor(public status: number, message: string) {
    super(message)
  }
}

function resolveAuthor(): string {
  if (process.env.IDEKUBE_DOCS_COMMENT_AUTHOR) return process.env.IDEKUBE_DOCS_COMMENT_AUTHOR
  try {
    const name = execFileSync('git', ['config', 'user.name'], { encoding: 'utf8' }).trim()
    if (name) return name
  } catch {}
  return os.userInfo().username
}

// ISO 8601 with the local offset, e.g. 2026-10-10T12:00:00+08:00
function now(): string {
  const d = new Date()
  const off = -d.getTimezoneOffset()
  const pad = (n: number) => String(Math.floor(Math.abs(n))).padStart(2, '0')
  const local = new Date(d.getTime() + off * 60_000).toISOString().slice(0, 19)
  return `${local}${off >= 0 ? '+' : '-'}${pad(off / 60)}:${pad(off % 60)}`
}

function newId(): string {
  return `c_${Date.now().toString(36)}_${randomBytes(2).toString('hex')}`
}

function readBody(req: IncomingMessage): Promise<any> {
  return new Promise((resolve, reject) => {
    let size = 0
    const chunks: Buffer[] = []
    req.on('data', (c: Buffer) => {
      size += c.length
      if (size <= MAX_BODY) chunks.push(c)
    })
    req.on('end', () => {
      if (size > MAX_BODY) return reject(new HttpError(413, 'body too large'))
      try {
        resolve(chunks.length ? JSON.parse(Buffer.concat(chunks).toString('utf8')) : {})
      } catch {
        reject(new HttpError(400, 'invalid JSON'))
      }
    })
    req.on('error', reject)
  })
}

function str(v: unknown, field: string, max = 20_000): string {
  if (typeof v !== 'string') throw new HttpError(400, `${field} must be a string`)
  if (v.length > max) throw new HttpError(400, `${field} too long`)
  return v
}

function sanitizeAnchor(a: any): Anchor | null {
  if (a == null) return null
  if (typeof a !== 'object') throw new HttpError(400, 'anchor must be an object')
  return {
    line: Number.isInteger(a.line) && a.line > 0 ? a.line : null,
    heading: a.heading == null ? null : str(a.heading, 'anchor.heading', 500),
    headingId: a.headingId == null ? null : str(a.headingId, 'anchor.headingId', 500),
    exact: str(a.exact, 'anchor.exact', 5000),
    prefix: str(a.prefix ?? '', 'anchor.prefix', 200),
    suffix: str(a.suffix ?? '', 'anchor.suffix', 200)
  }
}

// A fixed key order keeps JSON diffs stable.
function normalize(c: Comment): Comment {
  return {
    id: c.id,
    anchor: c.anchor,
    body: c.body,
    author: c.author,
    status: c.status,
    createdAt: c.createdAt,
    updatedAt: c.updatedAt,
    replies: c.replies.map((r) => ({ id: r.id, author: r.author, body: r.body, createdAt: r.createdAt }))
  }
}

export function prdComments({ srcDir, commentsDir }: Options): Plugin {
  const author = resolveAuthor()
  const locks = new Map<string, Promise<unknown>>()

  function checkPage(page: string | null): string {
    if (!page || !page.endsWith('.md') || page.includes('\0')) throw new HttpError(400, 'invalid page')
    const rel = path.posix.normalize(page)
    const abs = path.resolve(srcDir, rel)
    if (rel.startsWith('../') || path.isAbsolute(rel) || !abs.startsWith(srcDir + path.sep))
      throw new HttpError(400, 'invalid page')
    if (!existsSync(abs) || !statSync(abs).isFile()) throw new HttpError(400, 'page not found')
    return rel
  }

  const fileOf = (page: string) => path.join(commentsDir, page.replace(/\.md$/, '.json'))

  async function load(page: string): Promise<CommentFile> {
    try {
      const data = JSON.parse(await fs.readFile(fileOf(page), 'utf8'))
      return { page, comments: Array.isArray(data.comments) ? data.comments : [] }
    } catch (e: any) {
      if (e.code === 'ENOENT') return { page, comments: [] }
      throw e
    }
  }

  async function save(data: CommentFile): Promise<void> {
    const file = fileOf(data.page)
    if (data.comments.length === 0) {
      await fs.rm(file, { force: true })
      for (let dir = path.dirname(file); dir.startsWith(commentsDir + path.sep); dir = path.dirname(dir)) {
        if ((await fs.readdir(dir)).length) break
        await fs.rmdir(dir)
      }
      return
    }
    await fs.mkdir(path.dirname(file), { recursive: true })
    const tmp = `${file}.${process.pid}.${randomBytes(3).toString('hex')}.tmp`
    const json = JSON.stringify({ page: data.page, comments: data.comments.map(normalize) }, null, 2)
    await fs.writeFile(tmp, json + '\n', 'utf8')
    await fs.rename(tmp, file)
  }

  // Serialize read-modify-write per page file.
  function withLock<T>(page: string, fn: () => Promise<T>): Promise<T> {
    const prev = locks.get(page) ?? Promise.resolve()
    const next = prev.then(fn, fn)
    locks.set(page, next.catch(() => {}))
    return next
  }

  async function handle(req: IncomingMessage, res: ServerResponse) {
    // Same-origin only, so other sites cannot write local files via CSRF. Requiring JSON on
    // POST/PATCH forces a CORS preflight; DELETE always triggers one.
    if (req.method !== 'GET') {
      const origin = req.headers.origin
      if (origin && new URL(origin).host !== req.headers.host) throw new HttpError(403, 'cross-origin request')
      if (req.method !== 'DELETE' && !String(req.headers['content-type'] ?? '').startsWith('application/json'))
        throw new HttpError(415, 'content-type must be application/json')
    }
    const url = new URL(req.url ?? '/', 'http://localhost')
    const id = url.pathname.replace(/^\/+/, '') || null
    const page = checkPage(url.searchParams.get('page'))
    const send = (status: number, body: unknown) => {
      res.statusCode = status
      res.setHeader('Content-Type', 'application/json; charset=utf-8')
      res.end(JSON.stringify(body))
    }

    if (req.method === 'GET' && !id) return send(200, { ...(await load(page)), author })

    if (req.method === 'POST' && !id) {
      const input = await readBody(req)
      const body = str(input.body, 'body').trim()
      if (!body) throw new HttpError(400, 'body is empty')
      const anchor = sanitizeAnchor(input.anchor)
      const ts = now()
      const comment: Comment = {
        id: newId(), anchor, body, author, status: 'open', createdAt: ts, updatedAt: ts, replies: []
      }
      await withLock(page, async () => {
        const data = await load(page)
        data.comments.push(comment)
        await save(data)
      })
      return send(201, comment)
    }

    if (req.method === 'PATCH' && id) {
      const input = await readBody(req)
      const updated = await withLock(page, async () => {
        const data = await load(page)
        const c = data.comments.find((x) => x.id === id)
        if (!c) throw new HttpError(404, 'comment not found')
        if (input.body !== undefined) {
          const body = str(input.body, 'body').trim()
          if (!body) throw new HttpError(400, 'body is empty')
          c.body = body
        }
        if (input.status !== undefined) {
          if (input.status !== 'open' && input.status !== 'resolved') throw new HttpError(400, 'invalid status')
          c.status = input.status
        }
        if (input.reply !== undefined) {
          const body = str(input.reply, 'reply').trim()
          if (!body) throw new HttpError(400, 'reply is empty')
          c.replies.push({ id: newId(), author, body, createdAt: now() })
        }
        c.updatedAt = now()
        await save(data)
        return c
      })
      return send(200, updated)
    }

    if (req.method === 'DELETE' && id) {
      await withLock(page, async () => {
        const data = await load(page)
        const n = data.comments.length
        data.comments = data.comments.filter((x) => x.id !== id)
        if (data.comments.length === n) throw new HttpError(404, 'comment not found')
        await save(data)
      })
      return send(200, { ok: true })
    }

    throw new HttpError(405, 'method not allowed')
  }

  return {
    name: 'prd-comments',
    apply: 'serve',
    configureServer(server) {
      server.middlewares.use(API_BASE, (req, res) => {
        handle(req, res).catch((e) => {
          const status = e instanceof HttpError ? e.status : 500
          if (status === 500) server.config.logger.error(`[prd-comments] ${e?.stack ?? e}`)
          if (!res.headersSent) {
            res.statusCode = status
            res.setHeader('Content-Type', 'application/json; charset=utf-8')
            res.end(JSON.stringify({ error: e?.message ?? String(e) }))
          }
        })
      })
      server.config.logger.info(
        `  [prd-comments] author=${author}, writing to ${path.relative(process.cwd(), commentsDir)}/`
      )
    }
  }
}
