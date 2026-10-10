import DefaultTheme from 'vitepress/theme'
import type { Theme } from 'vitepress'
import { h } from 'vue'
import CommentLayer from './comments/CommentLayer.vue'
import CommentNavButton from './comments/CommentNavButton.vue'
import './custom.css'

export default {
  extends: DefaultTheme,
  Layout: () =>
    h(DefaultTheme.Layout, null, {
      'nav-bar-content-after': () => h(CommentNavButton),
      'layout-bottom': () => h(CommentLayer)
    })
} satisfies Theme
