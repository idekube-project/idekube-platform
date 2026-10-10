// Stored at docs/prd/reviews/comments/<page>.json; shared by server and client.

export interface Anchor {
  /** 1-based source line of the enclosing block; may drift after edits. */
  line: number | null
  heading: string | null
  headingId: string | null
  /** W3C TextQuoteSelector used to re-anchor on the rendered page. */
  exact: string
  prefix: string
  suffix: string
}

export interface Reply {
  id: string
  author: string
  body: string
  createdAt: string
}

export interface Comment {
  id: string
  /** null for page-level comments. */
  anchor: Anchor | null
  body: string
  author: string
  status: 'open' | 'resolved'
  createdAt: string
  updatedAt: string
  replies: Reply[]
}

export interface CommentFile {
  /** Relative to docs/prd, e.g. 02-domain/state-machines.md */
  page: string
  comments: Comment[]
}
