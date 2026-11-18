import { yaml } from '@codemirror/lang-yaml'
import { HighlightStyle, syntaxHighlighting } from '@codemirror/language'
import { EditorView } from '@codemirror/view'
import { tags } from '@lezer/highlight'

// Colours come from the design tokens, so the editor follows both themes.
export const editorTheme = [
  yaml(),
  EditorView.theme({
    '&': {
      backgroundColor: 'var(--surface)',
      color: 'var(--fg)',
      border: '1px solid var(--line)',
      borderRadius: '0.5rem',
      fontSize: '13px',
    },
    '&.cm-focused': { outline: '2px solid var(--brand)', outlineOffset: '-1px' },
    '.cm-scroller': { fontFamily: 'inherit', lineHeight: '1.6' },
    '.cm-content': { caretColor: 'var(--fg)' },
    '.cm-cursor, .cm-dropCursor': { borderLeftColor: 'var(--fg)' },
    '.cm-gutters': {
      backgroundColor: 'var(--raised)',
      color: 'var(--subtle)',
      border: 'none',
      borderRight: '1px solid var(--line)',
      borderRadius: '0.5rem 0 0 0.5rem',
    },
    '.cm-activeLine': { backgroundColor: 'transparent' },
    '&.cm-focused .cm-activeLine': { backgroundColor: 'var(--raised)' },
    '.cm-activeLineGutter': { backgroundColor: 'var(--line)', color: 'var(--fg)' },
    '&.cm-focused > .cm-scroller > .cm-selectionLayer .cm-selectionBackground, .cm-selectionBackground, .cm-content ::selection':
      { backgroundColor: 'var(--brand-soft)' },
    '.cm-matchingBracket': { backgroundColor: 'var(--brand-soft)', outline: 'none' },
    '.cm-searchMatch': { backgroundColor: 'var(--warn-soft)' },
    '.cm-tooltip': {
      backgroundColor: 'var(--surface)',
      color: 'var(--fg)',
      border: '1px solid var(--line)',
      borderRadius: '0.375rem',
    },
    '.cm-tooltip-autocomplete > ul > li[aria-selected]': {
      backgroundColor: 'var(--raised)',
      color: 'var(--fg)',
    },
    '.cm-panels': { backgroundColor: 'var(--raised)', color: 'var(--fg)' },
    '.cm-diagnostic-error': { borderLeftColor: 'var(--danger)' },
    '.cm-diagnostic-warning': { borderLeftColor: 'var(--warn-text)' },
    '.cm-changedLine': { backgroundColor: 'var(--brand-soft)' },
    '.cm-changedText': { backgroundColor: 'transparent', textDecoration: 'underline var(--brand)' },
    '.cm-deletedChunk': { backgroundColor: 'var(--danger-soft)' },
    '.cm-deletedChunk del': { color: 'var(--danger-text)', textDecoration: 'line-through' },
    '.cm-changeGutter': { width: '3px', paddingLeft: '0' },
    '.cm-changedLineGutter': { backgroundColor: 'var(--brand)' },
    '.cm-deletedLineGutter': { backgroundColor: 'var(--danger)' },
  }),
  syntaxHighlighting(
    HighlightStyle.define([
      { tag: [tags.propertyName, tags.definition(tags.propertyName)], color: 'var(--brand-text)' },
      { tag: [tags.string, tags.special(tags.string), tags.content], color: 'var(--info-text)' },
      { tag: [tags.number, tags.bool, tags.null, tags.atom], color: 'var(--warn-text)' },
      { tag: tags.comment, color: 'var(--subtle)', fontStyle: 'italic' },
      {
        tag: [tags.meta, tags.keyword, tags.labelName, tags.typeName],
        color: 'var(--danger-text)',
      },
      {
        tag: [tags.punctuation, tags.separator, tags.squareBracket, tags.brace],
        color: 'var(--muted)',
      },
    ]),
  ),
]
