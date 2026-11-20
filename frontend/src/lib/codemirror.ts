import { yaml } from '@codemirror/lang-yaml'
import { HighlightStyle, syntaxHighlighting } from '@codemirror/language'
import { EditorView } from '@codemirror/view'
import { tags } from '@lezer/highlight'

// Colours come from the design tokens, so the editor follows both themes.
export const editorTheme = [
  yaml(),
  EditorView.theme({
    '&': {
      backgroundColor: 'var(--card)',
      color: 'var(--foreground)',
      border: '1px solid var(--border)',
      borderRadius: '0.5rem',
      fontSize: '13px',
    },
    '&.cm-focused': { outline: '2px solid var(--primary)', outlineOffset: '-1px' },
    '.cm-scroller': { fontFamily: 'inherit', lineHeight: '1.6' },
    '.cm-content': { caretColor: 'var(--foreground)' },
    '.cm-cursor, .cm-dropCursor': { borderLeftColor: 'var(--foreground)' },
    '.cm-gutters': {
      backgroundColor: 'var(--muted)',
      color: 'var(--muted-foreground)',
      border: 'none',
      borderRight: '1px solid var(--border)',
      borderRadius: '0.5rem 0 0 0.5rem',
    },
    '.cm-activeLine': { backgroundColor: 'transparent' },
    '&.cm-focused .cm-activeLine': { backgroundColor: 'var(--muted)' },
    '.cm-activeLineGutter': { backgroundColor: 'var(--border)', color: 'var(--foreground)' },
    '&.cm-focused > .cm-scroller > .cm-selectionLayer .cm-selectionBackground, .cm-selectionBackground, .cm-content ::selection':
      { backgroundColor: 'color-mix(in oklab, var(--primary) 12%, transparent)' },
    '.cm-matchingBracket': {
      backgroundColor: 'color-mix(in oklab, var(--primary) 12%, transparent)',
      outline: 'none',
    },
    '.cm-searchMatch': { backgroundColor: 'color-mix(in oklab, var(--warning) 15%, transparent)' },
    '.cm-tooltip': {
      backgroundColor: 'var(--card)',
      color: 'var(--foreground)',
      border: '1px solid var(--border)',
      borderRadius: '0.375rem',
    },
    '.cm-tooltip-autocomplete > ul > li[aria-selected]': {
      backgroundColor: 'var(--muted)',
      color: 'var(--foreground)',
    },
    '.cm-panels': { backgroundColor: 'var(--muted)', color: 'var(--foreground)' },
    '.cm-diagnostic-error': { borderLeftColor: 'var(--destructive)' },
    '.cm-diagnostic-warning': { borderLeftColor: 'var(--warning)' },
    '.cm-changedLine': { backgroundColor: 'color-mix(in oklab, var(--primary) 12%, transparent)' },
    '.cm-changedText': {
      backgroundColor: 'transparent',
      textDecoration: 'underline var(--primary)',
    },
    '.cm-deletedChunk': {
      backgroundColor: 'color-mix(in oklab, var(--destructive) 12%, transparent)',
    },
    '.cm-deletedChunk del': { color: 'var(--destructive)', textDecoration: 'line-through' },
    '.cm-changeGutter': { width: '3px', paddingLeft: '0' },
    '.cm-changedLineGutter': { backgroundColor: 'var(--primary)' },
    '.cm-deletedLineGutter': { backgroundColor: 'var(--destructive)' },
  }),
  syntaxHighlighting(
    HighlightStyle.define([
      { tag: [tags.propertyName, tags.definition(tags.propertyName)], color: 'var(--primary)' },
      { tag: [tags.string, tags.special(tags.string), tags.content], color: 'var(--info)' },
      { tag: [tags.number, tags.bool, tags.null, tags.atom], color: 'var(--warning)' },
      { tag: tags.comment, color: 'var(--muted-foreground)', fontStyle: 'italic' },
      {
        tag: [tags.meta, tags.keyword, tags.labelName, tags.typeName],
        color: 'var(--destructive)',
      },
      {
        tag: [tags.punctuation, tags.separator, tags.squareBracket, tags.brace],
        color: 'var(--muted-foreground)',
      },
    ]),
  ),
]
