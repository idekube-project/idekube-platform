<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { Download } from 'lucide-vue-next'
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { metaQuery } from '@/api/query'
import CopyBlock from '@/components/CopyBlock.vue'
import Modal from '@/components/common/Modal.vue'
import TabPanels from '@/components/common/TabPanels.vue'
import { Button } from '@/components/ui/button'
import { renderWorkerManifest } from '@/lib/workerManifest'

const open = defineModel<boolean>('open', { required: true })
const props = defineProps<{ name: string; token: string; domain: string }>()
const emit = defineEmits<{ done: [] }>()

const { t } = useI18n()
const { data: meta } = useQuery(metaQuery)

const tab = ref('helm')
const tabs = computed(() => [
  { value: 'helm', label: t('worker.installHelm') },
  { value: 'kubectl', label: t('worker.installKubectl') },
])

// The control plane is where this page is served from.
const origin = computed(() => window.location.origin)
const helmCommand = computed(() =>
  [
    `helm install ${props.name} oci://ghcr.io/idekube-project/charts/idekube-worker`,
    `  --namespace idekube-${props.name} --create-namespace`,
    `  --set controlPlane.url=${origin.value}`,
    `  --set token=${props.token}`,
    `  --set workspaces.domain=${props.domain || 'ws.example.org'}`,
    ...(origin.value.startsWith('http://') ? ['  --set controlPlane.insecure=true'] : []),
  ].join(' \\\n'),
)

const manifest = computed(() =>
  renderWorkerManifest({
    name: props.name,
    token: props.token,
    controlPlaneUrl: origin.value,
    domain: props.domain,
    version: meta.value?.version,
  }),
)

const applyCommand = computed(() => `kubectl apply -f idekube-worker-${props.name}.yaml`)

function downloadManifest() {
  const blob = new Blob([manifest.value], { type: 'application/yaml' })
  const url = URL.createObjectURL(blob)
  const link = document.createElement('a')
  link.href = url
  link.download = `idekube-worker-${props.name}.yaml`
  link.click()
  URL.revokeObjectURL(url)
}

let notified = false
watch(open, (isOpen, wasOpen) => {
  if (isOpen) {
    notified = false
    tab.value = 'helm'
  } else if (wasOpen && !notified) {
    notified = true
    emit('done')
  }
})

function finish() {
  open.value = false
}
</script>

<template>
  <Modal
    v-model:open="open"
    size="xl"
    :title="t('worker.installTitle')"
    :description="t('worker.installBody')"
  >
    <TabPanels v-model="tab" :tabs :label="t('worker.installMethod')">
      <template #helm>
        <div class="min-w-0 space-y-2">
          <p class="text-muted-foreground text-xs">{{ t('worker.installHelmHint') }}</p>
          <CopyBlock :text="helmCommand" />
        </div>
      </template>
      <template #kubectl>
        <div class="min-w-0 space-y-3">
          <div class="flex flex-wrap items-center justify-between gap-2">
            <p class="text-muted-foreground text-xs">{{ t('worker.installKubectlHint') }}</p>
            <Button variant="outline" size="sm" @click="downloadManifest">
              <Download aria-hidden="true" />{{ t('worker.downloadYaml') }}
            </Button>
          </div>
          <CopyBlock :text="applyCommand" />
          <CopyBlock :text="manifest" max-height="max-h-72" />
        </div>
      </template>
    </TabPanels>
    <footer class="mt-4 flex justify-end">
      <Button @click="finish">{{ t('worker.done') }}</Button>
    </footer>
  </Modal>
</template>
