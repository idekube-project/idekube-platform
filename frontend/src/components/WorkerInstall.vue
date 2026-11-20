<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import CopyBlock from '@/components/CopyBlock.vue'
import { Button } from '@/components/ui/button'
import Modal from '@/components/common/Modal.vue'

const open = defineModel<boolean>('open', { required: true })
const props = defineProps<{ name: string; token: string; domain: string }>()
defineEmits<{ done: [] }>()

const { t } = useI18n()

// The control plane is where this page is served from.
const command = computed(() =>
  [
    `helm install ${props.name} oci://ghcr.io/idekube-project/charts/idekube-worker`,
    `  --namespace idekube-${props.name} --create-namespace`,
    `  --set controlPlane.url=${window.location.origin}`,
    `  --set token=${props.token}`,
    `  --set workspaces.domain=${props.domain || 'ws.example.org'}`,
  ].join(' \\\n'),
)
</script>

<template>
  <Modal
    v-model:open="open"
    :title="t('worker.installTitle')"
    :description="t('worker.installBody')"
  >
    <CopyBlock :text="command" />
    <footer class="mt-4 flex justify-end">
      <Button @click="((open = false), $emit('done'))">{{ t('worker.done') }}</Button>
    </footer>
  </Modal>
</template>
