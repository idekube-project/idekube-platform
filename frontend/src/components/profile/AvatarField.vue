<script setup lang="ts">
import { Trash2, Upload } from 'lucide-vue-next'
import { computed, useTemplateRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, unwrap } from '@/api/client'
import { Button } from '@/components/ui/button'
import { useAction } from '@/composables/action'
import { useMe } from '@/composables/me'
import { toast } from '@/composables/toast'
import Avatar from './Avatar.vue'

const MAX_AVATAR_BYTES = 4 * 1024 * 1024

const { t } = useI18n()
const { me } = useMe()
const impersonating = computed(() => !!me.value?.impersonator)
const input = useTemplateRef('input')

const upload = useAction(
  (file: File) =>
    unwrap(
      api.PUT('/v1/users/me/avatar', {
        body: file as never,
        bodySerializer: (body) => body as never,
        headers: { 'content-type': file.type },
      }),
    ),
  { invalidate: ['users'], success: () => t('profile.avatarSaved') },
)
const remove = useAction(() => unwrap(api.DELETE('/v1/users/me/avatar')), {
  invalidate: ['users'],
  success: () => t('profile.avatarRemoved'),
})
function picked(event: Event) {
  const target = event.target as HTMLInputElement
  const file = target.files?.[0]
  target.value = ''
  if (!file) return
  if (file.size > MAX_AVATAR_BYTES) {
    toast.error(t('profile.avatarTooLarge'))
    return
  }
  upload.mutate(file)
}
</script>

<template>
  <div v-if="me" class="flex items-center gap-4">
    <Avatar :name="me.username" :url="me.avatar_url" size="lg" />
    <div class="flex flex-wrap gap-2">
      <input
        ref="input"
        type="file"
        accept="image/png,image/jpeg,image/gif,image/webp"
        hidden
        @change="picked"
      />
      <Button
        variant="outline"
        size="sm"
        :loading="upload.isPending.value"
        :disabled="impersonating || remove.isPending.value"
        @click="input?.click()"
      >
        <Upload />{{ t('profile.uploadAvatar') }}
      </Button>
      <Button
        v-if="me.avatar_url"
        size="sm"
        variant="ghost"
        :loading="remove.isPending.value"
        :disabled="impersonating || upload.isPending.value"
        @click="remove.mutate()"
      >
        <Trash2 />{{ t('profile.removeAvatar') }}
      </Button>
    </div>
  </div>
</template>
