<script setup lang="ts">
import { lintGutter, setDiagnostics, type Diagnostic } from '@codemirror/lint'
import { Compartment, EditorSelection, EditorState, type Text } from '@codemirror/state'
import { EditorView } from '@codemirror/view'
import { basicSetup } from 'codemirror'
import { onBeforeUnmount, onMounted, shallowRef, useTemplateRef, watch } from 'vue'
import type { Schemas } from '@/api/client'
import { editorTheme } from '@/lib/codemirror'

type Problem = Schemas['Problem']

const model = defineModel<string>({ required: true })
const props = defineProps<{ label: string; problems?: Problem[]; readonly?: boolean }>()

const host = useTemplateRef('host')
const view = shallowRef<EditorView>()
const readOnlyCompartment = new Compartment()
const readOnlyExtensions = (ro: boolean) => [
  EditorState.readOnly.of(ro),
  EditorView.editable.of(!ro),
]

function diagnostic(doc: Text, problem: Problem): Diagnostic {
  const message = problem.path ? `${problem.path}: ${problem.message}` : problem.message
  const severity = problem.severity === 'error' ? 'error' : 'warning'
  if (!problem.line || problem.line > doc.lines) return { from: 0, to: 0, severity, message }
  const line = doc.line(problem.line)
  const from = Math.min(line.from + Math.max(problem.column - 1, 0), line.to)
  return { from, to: line.to, severity, message }
}

function showProblems() {
  const editor = view.value
  if (!editor) return
  const doc = editor.state.doc
  editor.dispatch(
    setDiagnostics(
      editor.state,
      (props.problems ?? []).map((p) => diagnostic(doc, p)),
    ),
  )
}

onMounted(() => {
  view.value = new EditorView({
    parent: host.value!,
    state: EditorState.create({
      doc: model.value,
      extensions: [
        basicSetup,
        editorTheme,
        lintGutter(),
        EditorState.tabSize.of(2),
        readOnlyCompartment.of(readOnlyExtensions(!!props.readonly)),
        EditorView.contentAttributes.of({ 'aria-label': props.label }),
        EditorView.updateListener.of((update) => {
          if (update.docChanged) model.value = update.state.doc.toString()
        }),
      ],
    }),
  })
  showProblems()
})
onBeforeUnmount(() => view.value?.destroy())

watch(model, (value) => {
  const editor = view.value
  if (editor && value !== editor.state.doc.toString())
    editor.dispatch({ changes: { from: 0, to: editor.state.doc.length, insert: value } })
})
watch(() => props.problems, showProblems)
watch(
  () => !!props.readonly,
  (ro) => {
    view.value?.dispatch({
      effects: readOnlyCompartment.reconfigure(readOnlyExtensions(ro)),
    })
  },
)

defineExpose({
  goto(lineNumber: number) {
    const editor = view.value
    if (!editor || lineNumber < 1 || lineNumber > editor.state.doc.lines) return
    const line = editor.state.doc.line(lineNumber)
    editor.dispatch({
      selection: EditorSelection.cursor(line.from),
      effects: EditorView.scrollIntoView(line.from, { y: 'center' }),
    })
    editor.focus()
  },
})
</script>

<template>
  <div ref="host" class="font-mono [&_.cm-editor]:max-h-[70vh] [&_.cm-editor]:min-h-64" />
</template>
