import type { Anchor } from '../../comments/types'

// Anchors are W3C TextQuoteSelectors over the concatenated text of .vp-doc, so they
// survive re-rendering and fall back to the best prefix/suffix match after edits.

const CONTEXT = 32
const SKIP = '.header-anchor, .lang, button, script, style'

export interface TextIndex {
  root: Element
  text: string
  nodes: Text[]
  starts: number[]
}

export function buildIndex(root: Element): TextIndex {
  const nodes: Text[] = []
  const starts: number[] = []
  let text = ''
  const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT, {
    acceptNode: (n) =>
      n.parentElement?.closest(SKIP) ? NodeFilter.FILTER_REJECT : NodeFilter.FILTER_ACCEPT
  })
  for (let n = walker.nextNode(); n; n = walker.nextNode()) {
    nodes.push(n as Text)
    starts.push(text.length)
    text += (n as Text).data
  }
  return { root, text, nodes, starts }
}

function pointToOffset(idx: TextIndex, node: Node, offset: number): number {
  const i = idx.nodes.indexOf(node as Text)
  if (i >= 0) return idx.starts[i] + Math.min(offset, (node as Text).data.length)
  // Element boundary: first indexed text node after it (nodes are in document order).
  const point = document.createRange()
  point.setStart(node, offset)
  let lo = 0
  let hi = idx.nodes.length
  while (lo < hi) {
    const mid = (lo + hi) >> 1
    if (point.comparePoint(idx.nodes[mid], 0) >= 0) hi = mid
    else lo = mid + 1
  }
  return lo < idx.nodes.length ? idx.starts[lo] : idx.text.length
}

export function offsetsToRange(idx: TextIndex, start: number, end: number): Range | null {
  const locate = (pos: number, preferNext: boolean): [Text, number] | null => {
    for (let i = 0; i < idx.nodes.length; i++) {
      const s = idx.starts[i]
      const e = s + idx.nodes[i].data.length
      if (pos < e || (pos === e && !(preferNext && i + 1 < idx.nodes.length))) {
        if (pos >= s) return [idx.nodes[i], pos - s]
      }
    }
    return null
  }
  const a = locate(start, true)
  const b = locate(end, false)
  if (!a || !b) return null
  const range = document.createRange()
  range.setStart(a[0], a[1])
  range.setEnd(b[0], b[1])
  return range
}

function headingText(h: Element): string {
  const clone = h.cloneNode(true) as Element
  clone.querySelectorAll(SKIP).forEach((x) => x.remove())
  return (clone.textContent ?? '').trim()
}

export function describeRange(idx: TextIndex, range: Range): Anchor | null {
  if (!idx.root.contains(range.startContainer) || !idx.root.contains(range.endContainer)) return null
  const start = pointToOffset(idx, range.startContainer, range.startOffset)
  const end = pointToOffset(idx, range.endContainer, range.endOffset)
  const exact = idx.text.slice(start, end)
  if (!exact.trim()) return null

  const startEl =
    range.startContainer.nodeType === Node.ELEMENT_NODE
      ? (range.startContainer as Element)
      : range.startContainer.parentElement
  const lineEl = startEl?.closest('[data-line]')

  let heading: Element | null = null
  for (const h of idx.root.querySelectorAll('h1, h2, h3, h4')) {
    if (range.comparePoint(h, 0) < 0 || h.contains(range.startContainer)) heading = h
    else break
  }

  return {
    line: lineEl ? Number(lineEl.getAttribute('data-line')) : null,
    heading: heading ? headingText(heading) : null,
    headingId: heading?.id || null,
    exact,
    prefix: idx.text.slice(Math.max(0, start - CONTEXT), start),
    suffix: idx.text.slice(end, end + CONTEXT)
  }
}

export function locate(idx: TextIndex, anchor: Anchor): [number, number] | null {
  const { text } = idx
  let best: [number, number] | null = null
  let bestScore = -1
  for (let pos = text.indexOf(anchor.exact); pos >= 0; pos = text.indexOf(anchor.exact, pos + 1)) {
    const end = pos + anchor.exact.length
    let score = 0
    for (let k = 1; k <= anchor.prefix.length && text[pos - k] === anchor.prefix[anchor.prefix.length - k]; k++) score++
    for (let k = 0; k < anchor.suffix.length && text[end + k] === anchor.suffix[k]; k++) score++
    if (score > bestScore) {
      best = [pos, end]
      bestScore = score
      if (score === anchor.prefix.length + anchor.suffix.length) break
    }
  }
  return best
}

export function offsetAtPoint(idx: TextIndex, x: number, y: number): number | null {
  const doc = document as any
  let node: Node | null = null
  let offset = 0
  if (doc.caretPositionFromPoint) {
    const p = doc.caretPositionFromPoint(x, y)
    if (p) [node, offset] = [p.offsetNode, p.offset]
  } else if (doc.caretRangeFromPoint) {
    const r: Range | null = doc.caretRangeFromPoint(x, y)
    if (r) [node, offset] = [r.startContainer, r.startOffset]
  }
  if (!node || !idx.root.contains(node)) return null
  return pointToOffset(idx, node, offset)
}
