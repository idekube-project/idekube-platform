<script setup lang="ts">
import { unifiedMergeView } from '@codemirror/merge'
import { EditorState } from '@codemirror/state'
import { EditorView, lineNumbers } from '@codemirror/view'
import { onBeforeUnmount, onMounted, shallowRef, useTemplateRef, watch } from 'vue'
import { editorTheme } from '@/lib/codemirror'

// The modified document, with what changed since the original marked inline.
const props = defineProps<{ original: string; modified: string; label: string }>()

const host = useTemplateRef('host')
const view = shallowRef<EditorView>()

function render() {
  view.value?.destroy()
  view.value = new EditorView({
    parent: host.value!,
    state: EditorState.create({
      doc: props.modified,
      extensions: [
        lineNumbers(),
        editorTheme,
        EditorState.readOnly.of(true),
        EditorView.editable.of(false),
        EditorView.contentAttributes.of({ 'aria-label': props.label }),
        unifiedMergeView({ original: props.original, mergeControls: false, gutter: true }),
      ],
    }),
  })
}

onMounted(render)
onBeforeUnmount(() => view.value?.destroy())
watch(() => [props.original, props.modified], render)
</script>

<template>
  <div ref="host" class="font-mono [&_.cm-editor]:max-h-[70vh]" />
</template>
