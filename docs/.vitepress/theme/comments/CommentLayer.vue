<script setup lang="ts">
import { useData } from 'vitepress'
import { computed, nextTick, onMounted, onUnmounted, reactive, ref, watch } from 'vue'
import type { Anchor, Comment } from '../../comments/types'
import {
  buildIndex,
  describeRange,
  locate,
  offsetAtPoint,
  offsetsToRange,
  type TextIndex
} from './anchor'
import { create, load, remove, restorePanelOpen, setPanelOpen, store, update } from './store'
import './comments.css'

const { page } = useData()
const mounted = ref(false)
const supportsHighlight = typeof CSS !== 'undefined' && 'highlights' in CSS
const docRoot = () => document.querySelector('.VPDoc .vp-doc')

// null when the quoted text no longer exists on the page.
const positions = ref(new Map<string, [number, number] | null>())
let index: TextIndex | null = null

function setHighlight(name: string, ranges: Range[]) {
  if (!supportsHighlight) return
  const registry = (CSS as any).highlights
  if (ranges.length) registry.set(name, new (window as any).Highlight(...ranges))
  else registry.delete(name)
}

function refresh() {
  const root = docRoot()
  index = root ? buildIndex(root) : null
  const map = new Map<string, [number, number] | null>()
  const ranges: Range[] = []
  if (index) {
    for (const c of store.comments) {
      if (!c.anchor) continue
      const pos = locate(index, c.anchor)
      map.set(c.id, pos)
      const r = pos && c.status === 'open' ? offsetsToRange(index, pos[0], pos[1]) : null
      if (r) ranges.push(r)
    }
  }
  positions.value = map
  setHighlight('prd-comment', ranges)
}

let refreshTimer: ReturnType<typeof setTimeout> | undefined
function scheduleRefresh() {
  clearTimeout(refreshTimer)
  refreshTimer = setTimeout(refresh, 150)
}

const isOrphan = (c: Comment) => !!c.anchor && positions.value.get(c.id) === null

const visible = computed(() => {
  const key = (c: Comment) => (c.anchor ? positions.value.get(c.id)?.[0] ?? Number.MAX_SAFE_INTEGER : -1)
  return store.comments
    .filter((c) => store.showResolved || c.status === 'open')
    .sort((a, b) => key(a) - key(b))
})
const resolvedCount = computed(() => store.comments.filter((c) => c.status === 'resolved').length)

const pending = reactive({ show: false, x: 0, y: 0, anchor: null as Anchor | null })
const draft = reactive({ show: false, x: 0, y: 0, anchor: null as Anchor | null, text: '', saving: false })
const draftInput = ref<HTMLTextAreaElement>()

function clampX(x: number, width: number) {
  return Math.max(8, Math.min(x, window.scrollX + document.documentElement.clientWidth - width - 8))
}

function checkSelection() {
  const sel = window.getSelection()
  const root = docRoot()
  if (!store.enabled || !root || !sel || sel.isCollapsed || !sel.rangeCount) {
    pending.show = false
    return
  }
  const range = sel.getRangeAt(0)
  const anchor = describeRange(buildIndex(root), range)
  if (!anchor) {
    pending.show = false
    return
  }
  const rects = range.getClientRects()
  const rect = rects[rects.length - 1] ?? range.getBoundingClientRect()
  Object.assign(pending, {
    show: true,
    x: clampX(rect.right + window.scrollX - 20, 90),
    y: rect.bottom + window.scrollY + 6,
    anchor
  })
}

function startDraft() {
  Object.assign(draft, {
    show: true,
    x: clampX(pending.x - 160, 360),
    y: pending.y,
    anchor: pending.anchor,
    text: ''
  })
  pending.show = false
  nextTick(() => draftInput.value?.focus())
}

function cancelDraft() {
  draft.show = false
}

async function saveDraft() {
  if (!draft.text.trim() || draft.saving) return
  draft.saving = true
  const c = await create(draft.anchor, draft.text)
  draft.saving = false
  if (!c) return
  draft.show = false
  window.getSelection()?.removeAllRanges()
  setPanelOpen(true)
  await nextTick()
  refresh()
  focusComment(c.id, false)
}

const pageDraft = reactive({ show: false, text: '', saving: false })
const pageDraftInput = ref<HTMLTextAreaElement>()

function startPageDraft() {
  pageDraft.show = true
  pageDraft.text = ''
  nextTick(() => pageDraftInput.value?.focus())
}

async function savePageDraft() {
  if (!pageDraft.text.trim() || pageDraft.saving) return
  pageDraft.saving = true
  const c = await create(null, pageDraft.text)
  pageDraft.saving = false
  if (c) pageDraft.show = false
}

const activeId = ref<string | null>(null)
const replying = reactive({ id: '', text: '' })
const editing = reactive({ id: '', text: '' })
const confirmingDelete = ref('')
let activeTimer: ReturnType<typeof setTimeout> | undefined

function focusComment(id: string, scrollDoc = true) {
  activeId.value = id
  const pos = positions.value.get(id)
  const r = pos && index ? offsetsToRange(index, pos[0], pos[1]) : null
  if (r) {
    if (scrollDoc) {
      const top = r.getBoundingClientRect().top + window.scrollY - window.innerHeight / 3
      window.scrollTo({ top, behavior: 'smooth' })
    }
    setHighlight('prd-comment-active', [r])
    clearTimeout(activeTimer)
    activeTimer = setTimeout(() => setHighlight('prd-comment-active', []), 1800)
  }
  nextTick(() =>
    document.getElementById(`prd-cmt-${id}`)?.scrollIntoView({ block: 'nearest', behavior: 'smooth' })
  )
}

function focusCardInput(id: string) {
  nextTick(() => document.querySelector<HTMLTextAreaElement>(`#prd-cmt-${id} textarea`)?.focus())
}

function startReply(c: Comment) {
  Object.assign(replying, { id: c.id, text: '' })
  editing.id = ''
  focusCardInput(c.id)
}

function startEdit(c: Comment) {
  Object.assign(editing, { id: c.id, text: c.body })
  replying.id = ''
  focusCardInput(c.id)
}

async function submitReply(c: Comment) {
  if (!replying.text.trim()) return
  if (await update(c.id, { reply: replying.text })) replying.id = ''
}

async function submitEdit(c: Comment) {
  if (!editing.text.trim()) return
  if (await update(c.id, { body: editing.text })) editing.id = ''
}

async function toggleStatus(c: Comment) {
  await update(c.id, { status: c.status === 'open' ? 'resolved' : 'open' })
}

async function confirmRemove(c: Comment) {
  if (confirmingDelete.value !== c.id) {
    confirmingDelete.value = c.id
    return
  }
  confirmingDelete.value = ''
  await remove(c.id)
}

const fmtTime = (t: string) => t.slice(0, 16).replace('T', ' ')
const truncate = (s: string, n = 140) => (s.length > n ? s.slice(0, n) + '…' : s)

function onMouseUp(e: MouseEvent) {
  if ((e.target as Element | null)?.closest?.('.prd-cmt-ui')) return
  setTimeout(checkSelection)
}

function onKeyUp(e: KeyboardEvent) {
  if (e.key === 'Escape') {
    pending.show = false
    draft.show = false
  } else if (e.shiftKey) setTimeout(checkSelection)
}

function onClick(e: MouseEvent) {
  if (!index || !window.getSelection()?.isCollapsed) return
  if (!(e.target as Element | null)?.closest?.('.vp-doc')) return
  const off = offsetAtPoint(index, e.clientX, e.clientY)
  if (off == null) return
  const hit = store.comments.find((c) => {
    const pos = positions.value.get(c.id)
    return c.status === 'open' && pos && pos[0] <= off && off < pos[1]
  })
  if (hit) {
    setPanelOpen(true)
    focusComment(hit.id, false)
  }
}

// Agents may edit the comment files while the page is open.
async function onFocus() {
  if (!store.page || draft.show || pageDraft.show || replying.id || editing.id) return
  await load(store.page)
}

let observer: MutationObserver | undefined

onMounted(() => {
  mounted.value = true
  restorePanelOpen()
  document.addEventListener('mouseup', onMouseUp)
  document.addEventListener('keyup', onKeyUp)
  document.addEventListener('click', onClick)
  window.addEventListener('focus', onFocus)
  // Re-anchor after route changes, HMR and async mermaid renders. The comment UI is
  // teleported to body, outside the observed subtree, so refreshes cannot loop.
  observer = new MutationObserver(scheduleRefresh)
  observer.observe(document.getElementById('VPContent') ?? document.body, {
    childList: true,
    subtree: true,
    characterData: true
  })

  watch(
    () => page.value.filePath,
    async (filePath) => {
      pending.show = false
      draft.show = false
      pageDraft.show = false
      await load(filePath)
      await nextTick()
      refresh()
    },
    { immediate: true }
  )
  watch(() => store.comments, scheduleRefresh, { deep: true })
  watch(
    () => store.panelOpen && store.enabled,
    (open) => document.documentElement.classList.toggle('prd-cmt-open', open),
    { immediate: true }
  )
})

onUnmounted(() => {
  document.removeEventListener('mouseup', onMouseUp)
  document.removeEventListener('keyup', onKeyUp)
  document.removeEventListener('click', onClick)
  window.removeEventListener('focus', onFocus)
  observer?.disconnect()
})
</script>

<template>
  <Teleport v-if="mounted && store.enabled" to="body">
    <button
      v-if="pending.show"
      class="prd-cmt-ui prd-cmt-pick"
      :style="{ left: `${pending.x}px`, top: `${pending.y}px` }"
      @mousedown.prevent
      @click="startDraft"
    >
      💬 评论
    </button>

    <div
      v-if="draft.show"
      class="prd-cmt-ui prd-cmt-draft"
      :style="{ left: `${draft.x}px`, top: `${draft.y}px` }"
    >
      <blockquote class="quote">{{ truncate(draft.anchor?.exact ?? '', 200) }}</blockquote>
      <textarea
        ref="draftInput"
        v-model="draft.text"
        rows="4"
        placeholder="写下评论…（⌘/Ctrl+Enter 保存，Esc 取消）"
        @keydown.enter.meta.prevent="saveDraft"
        @keydown.enter.ctrl.prevent="saveDraft"
        @keydown.esc.prevent="cancelDraft"
      />
      <div class="row">
        <span class="hint">L{{ draft.anchor?.line ?? '?' }} · {{ store.author }}</span>
        <button class="btn" @click="cancelDraft">取消</button>
        <button class="btn primary" :disabled="!draft.text.trim() || draft.saving" @click="saveDraft">
          保存
        </button>
      </div>
      <p v-if="store.error" class="error">{{ store.error }}</p>
    </div>

    <aside v-if="store.panelOpen" class="prd-cmt-ui prd-cmt-panel">
      <header>
        <strong>评论</strong>
        <span class="muted">{{ store.page }}</span>
        <button class="close" title="关闭" @click="setPanelOpen(false)">×</button>
      </header>
      <div class="toolbar">
        <button class="btn" @click="startPageDraft">＋ 页面评论</button>
        <label v-if="resolvedCount" class="muted">
          <input v-model="store.showResolved" type="checkbox" /> 显示已解决（{{ resolvedCount }}）
        </label>
      </div>
      <p v-if="store.error" class="error">{{ store.error }}</p>

      <div v-if="pageDraft.show" class="card">
        <textarea
          ref="pageDraftInput"
          v-model="pageDraft.text"
          rows="3"
          placeholder="针对整篇文档的评论…（⌘/Ctrl+Enter 保存）"
          @keydown.enter.meta.prevent="savePageDraft"
          @keydown.enter.ctrl.prevent="savePageDraft"
          @keydown.esc.prevent="pageDraft.show = false"
        />
        <div class="row">
          <button class="btn" @click="pageDraft.show = false">取消</button>
          <button class="btn primary" :disabled="!pageDraft.text.trim() || pageDraft.saving" @click="savePageDraft">
            保存
          </button>
        </div>
      </div>

      <p v-if="!visible.length && !pageDraft.show" class="empty">
        本页暂无{{ store.showResolved ? '' : '未解决的' }}评论。<br />在正文中选中文字即可添加评论。
      </p>

      <div
        v-for="c in visible"
        :id="`prd-cmt-${c.id}`"
        :key="c.id"
        class="card"
        :class="{ active: activeId === c.id, resolved: c.status === 'resolved' }"
      >
        <div v-if="c.anchor" class="anchor" @click="focusComment(c.id)">
          <span class="where">
            L{{ c.anchor.line ?? '?' }}<template v-if="c.anchor.heading"> · {{ c.anchor.heading }}</template>
          </span>
          <span v-if="isOrphan(c)" class="orphan">⚠ 原文已变更</span>
          <blockquote class="quote">{{ truncate(c.anchor.exact) }}</blockquote>
        </div>
        <div v-else class="anchor"><span class="where">页面评论</span></div>

        <template v-if="editing.id === c.id">
          <textarea
            v-model="editing.text"
            rows="3"
            @keydown.enter.meta.prevent="submitEdit(c)"
            @keydown.enter.ctrl.prevent="submitEdit(c)"
            @keydown.esc.prevent="editing.id = ''"
          />
          <div class="row">
            <button class="btn" @click="editing.id = ''">取消</button>
            <button class="btn primary" @click="submitEdit(c)">保存</button>
          </div>
        </template>
        <p v-else class="body">{{ c.body }}</p>
        <div class="meta">{{ c.author }} · {{ fmtTime(c.createdAt) }}</div>

        <div v-for="r in c.replies" :key="r.id" class="reply">
          <p class="body">{{ r.body }}</p>
          <div class="meta">{{ r.author }} · {{ fmtTime(r.createdAt) }}</div>
        </div>

        <template v-if="replying.id === c.id">
          <textarea
            v-model="replying.text"
            rows="2"
            placeholder="回复…（⌘/Ctrl+Enter 保存）"
            @keydown.enter.meta.prevent="submitReply(c)"
            @keydown.enter.ctrl.prevent="submitReply(c)"
            @keydown.esc.prevent="replying.id = ''"
          />
          <div class="row">
            <button class="btn" @click="replying.id = ''">取消</button>
            <button class="btn primary" @click="submitReply(c)">回复</button>
          </div>
        </template>

        <div class="actions">
          <button @click="startReply(c)">回复</button>
          <button @click="startEdit(c)">编辑</button>
          <button @click="toggleStatus(c)">{{ c.status === 'open' ? '解决' : '重新打开' }}</button>
          <button class="danger" @click="confirmRemove(c)">
            {{ confirmingDelete === c.id ? '确认删除？' : '删除' }}
          </button>
        </div>
      </div>
    </aside>
  </Teleport>
</template>
