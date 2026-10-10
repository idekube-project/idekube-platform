<script setup lang="ts">
import { openCount, setPanelOpen, store } from './store'
</script>

<template>
  <button
    v-if="store.enabled"
    class="prd-cmt-nav"
    :class="{ active: store.panelOpen }"
    title="评论面板（在正文中选中文字即可评论）"
    @click="setPanelOpen(!store.panelOpen)"
  >
    💬<span v-if="openCount" class="count">{{ openCount }}</span>
  </button>
</template>

<style scoped>
.prd-cmt-nav {
  display: flex;
  align-items: center;
  gap: 4px;
  margin-left: 12px;
  padding: 2px 10px;
  height: 30px;
  border: 1px solid var(--vp-c-divider);
  border-radius: 15px;
  font-size: 14px;
  color: var(--vp-c-text-1);
  transition: border-color 0.2s;
}
.prd-cmt-nav:hover,
.prd-cmt-nav.active {
  border-color: var(--vp-c-brand-1);
}
.count {
  min-width: 18px;
  padding: 0 5px;
  border-radius: 9px;
  background: var(--vp-c-brand-1);
  color: var(--vp-c-white);
  font-size: 12px;
  line-height: 18px;
  text-align: center;
}
</style>
