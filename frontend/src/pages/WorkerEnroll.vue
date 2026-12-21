<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query'
import { useEventListener } from '@vueuse/core'
import {
  ArrowLeft,
  CheckCircle2,
  ChevronRight,
  CircleAlert,
  ExternalLink,
  Globe,
  Info,
  KeyRound,
  LoaderCircle,
  RefreshCw,
  Save,
  ShieldAlert,
  TriangleAlert,
} from 'lucide-vue-next'
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { onBeforeRouteLeave, RouterLink, useRoute, useRouter } from 'vue-router'
import { api, unwrap } from '@/api/client'
import { apiQuery } from '@/api/query'
import CopyBlock from '@/components/CopyBlock.vue'
import CheckedInput from '@/components/common/CheckedInput.vue'
import EntriesEditor from '@/components/common/EntriesEditor.vue'
import FormField from '@/components/common/FormField.vue'
import RadioCards from '@/components/common/RadioCards.vue'
import State from '@/components/common/State.vue'
import TabPanels from '@/components/common/TabPanels.vue'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@/components/ui/collapsible'
import { Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { useAction } from '@/composables/action'
import { confirm } from '@/composables/confirm'
import { useMe } from '@/composables/me'
import { errorText } from '@/i18n/errors'
import { rules, violation } from '@/lib/rules'
import {
  EXPOSURE_MODES,
  INGRESS_NAMESPACE_PRESETS,
  INGRESS_PRESETS,
  WORKSPACE_SCHEMES,
  applyIngressPreset,
  checklistStatuses,
  createDefaultInstallDraft,
  defaultReleaseNamespace,
  defaultWorkspaceNamespace,
  draftFromWorker,
  isLocalhostUrl,
  isValidWorkspaceDomain,
  setWorkerTokenHandoff,
  takeWorkerTokenHandoff,
  toInstallConfig,
  valuesFileHelmCommand,
  warningSeverity,
  type ControlPlaneTlsMode,
  type ExposureMode,
  type IngressPreset,
  type InstallWarning,
  type ReplicaMode,
  type StepStatus,
  type WorkerInstallArtifacts,
  type WorkerInstallDraft,
} from '@/lib/workerInstall'
import { workerStatus } from '@/lib/workers'

const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const { can } = useMe()

const workerId = computed(() => (route.params.id as string | undefined) || '')
const isEdit = computed(() => Boolean(workerId.value))

const {
  data: worker,
  error: workerError,
  refetch: refetchWorker,
} = useQuery({
  ...apiQuery('/v1/workers/{worker_id}', () => ({
    params: { path: { worker_id: workerId.value } },
  })),
  enabled: isEdit,
  refetchInterval: ({ state }) => (state.data && !state.data.seen_at ? 3_000 : 15_000),
})

type PreviewState =
  | { status: 'idle' }
  | { status: 'loading'; key: string; previous: WorkerInstallArtifacts | null }
  | { status: 'ready'; key: string; artifacts: WorkerInstallArtifacts }
  | { status: 'error'; key: string; error: unknown; previous: WorkerInstallArtifacts | null }

const draft = ref<WorkerInstallDraft>(createDefaultInstallDraft())
const baseline = ref(JSON.stringify(draft.value))
const hydrated = ref(!isEdit.value)
const cpUrlTouched = ref(false)
const activeToken = ref('')
const previewState = ref<PreviewState>({ status: 'idle' })
const artifacts = computed<WorkerInstallArtifacts | null>(() => {
  const s = previewState.value
  if (s.status === 'ready') return s.artifacts
  if (s.status === 'loading' || s.status === 'error') return s.previous
  return null
})
const previewError = computed<unknown>(() =>
  previewState.value.status === 'error' ? previewState.value.error : null,
)
const previewLoading = computed(() => previewState.value.status === 'loading')
const artifactTab = ref('helm')
const runtimeAdvancedOpen = ref(false)
const annotationsOpen = ref(false)
const artifactsAnchor = ref<HTMLElement | null>(null)

let bypassingGuard = false
let previewTimer: ReturnType<typeof setTimeout> | undefined
let previewAbort: AbortController | undefined

const previewKey = computed(() =>
  JSON.stringify({
    name: draft.value.name,
    cfg: toInstallConfig(draft.value),
    token: activeToken.value,
  }),
)

function setReadyArtifacts(rendered: WorkerInstallArtifacts) {
  previewState.value = { status: 'ready', key: previewKey.value, artifacts: rendered }
}

const dirty = computed(() => hydrated.value && JSON.stringify(draft.value) !== baseline.value)

function settle() {
  baseline.value = JSON.stringify(draft.value)
}

onBeforeRouteLeave(
  () =>
    bypassingGuard ||
    !dirty.value ||
    confirm({
      title: t('form.discardTitle'),
      body: t('form.discardBody'),
      action: t('form.discard'),
    }),
)
useEventListener(
  window,
  'beforeunload',
  (event) => dirty.value && !bypassingGuard && event.preventDefault(),
)

const handoff = isEdit.value ? takeWorkerTokenHandoff(workerId.value) : undefined
if (handoff) {
  activeToken.value = handoff.token
  if (handoff.artifacts) {
    setReadyArtifacts(handoff.artifacts)
  }
}

watch(
  worker,
  (loaded) => {
    if (!loaded || hydrated.value) return
    draft.value = draftFromWorker(loaded, artifacts.value?.effective_config)
    runtimeAdvancedOpen.value = Boolean(
      draft.value.imageRegistry || draft.value.imagePullSecret || draft.value.existingSecret,
    )
    annotationsOpen.value = Object.keys(draft.value.ingressAnnotations).length > 0
    hydrated.value = true
    settle()
    if (previewState.value.status === 'ready') {
      // Handoff artifacts already match the loaded worker; align rendered key so no duplicate fetch fires.
      setReadyArtifacts(previewState.value.artifacts)
    } else {
      void fetchPreview(false)
    }
  },
  { immediate: true },
)

onMounted(() => {
  if (!isEdit.value) {
    void fetchPreview(false)
  } else if (handoff) {
    void nextTick(() => {
      artifactsAnchor.value?.scrollIntoView({ behavior: 'smooth', block: 'start' })
    })
  }
})

onBeforeUnmount(() => {
  if (previewTimer) clearTimeout(previewTimer)
  previewAbort?.abort()
})

async function fetchPreview(fromEdit: boolean) {
  if (!hydrated.value) return
  if (previewTimer) {
    clearTimeout(previewTimer)
    previewTimer = undefined
  }
  previewAbort?.abort()
  const controller = new AbortController()
  previewAbort = controller
  const requestKey = previewKey.value
  const previous = artifacts.value
  previewState.value = { status: 'loading', key: requestKey, previous }
  try {
    const installConfig = toInstallConfig(draft.value)
    let rendered: WorkerInstallArtifacts
    if (isEdit.value) {
      rendered = await unwrap(
        api.POST('/v1/workers/{worker_id}/install', {
          params: { path: { worker_id: workerId.value } },
          body: {
            install_config: fromEdit || dirty.value ? installConfig : undefined,
            save: false,
            token: activeToken.value || undefined,
          },
          signal: controller.signal,
        }),
      )
    } else {
      const trimmedName = draft.value.name.trim()
      const previewName = trimmedName && !violation(trimmedName, rules.label) ? trimmedName : ''
      rendered = await unwrap(
        api.POST('/v1/workers/install/preview', {
          body: {
            name: previewName,
            install_config: installConfig,
          },
          signal: controller.signal,
        }),
      )
    }
    if (controller.signal.aborted) return

    if (
      !cpUrlTouched.value &&
      !draft.value.controlPlaneUrl &&
      rendered.effective_config.control_plane_url
    ) {
      const wasClean = !dirty.value
      draft.value.controlPlaneUrl = rendered.effective_config.control_plane_url
      if (
        rendered.effective_config.control_plane_url.startsWith('http://') &&
        draft.value.controlPlaneTls === 'trusted'
      ) {
        draft.value.controlPlaneTls = 'insecure'
      }
      if (wasClean) {
        settle()
      }
    }
    setReadyArtifacts(rendered)
  } catch (err) {
    if (controller.signal.aborted) return
    previewState.value = { status: 'error', key: requestKey, error: err, previous }
  } finally {
    if (previewAbort === controller) {
      previewAbort = undefined
    }
  }
}

watch(previewKey, (nextKey) => {
  if (!hydrated.value) return
  if (previewState.value.status === 'ready' && previewState.value.key === nextKey) return
  if (previewState.value.status === 'loading' && previewState.value.key === nextKey) return
  if (previewTimer) clearTimeout(previewTimer)
  previewTimer = setTimeout(() => {
    previewTimer = undefined
    void fetchPreview(true)
  }, 300)
})

const effectiveName = computed(() => draft.value.name.trim() || worker.value?.name || 'worker')
const defaultReleaseNs = computed(() => defaultReleaseNamespace(effectiveName.value))
const defaultWorkspaceNs = computed(() => defaultWorkspaceNamespace(effectiveName.value))

const effectiveControlPlaneUrl = computed(
  () =>
    draft.value.controlPlaneUrl.trim() || artifacts.value?.effective_config.control_plane_url || '',
)
const cpUrlAlert = computed<'unset' | 'localhost' | 'http' | null>(() => {
  if (!effectiveControlPlaneUrl.value) return 'unset'
  if (isLocalhostUrl(effectiveControlPlaneUrl.value)) return 'localhost'
  if (effectiveControlPlaneUrl.value.startsWith('http://')) return 'http'
  return null
})

const domainError = computed(() => {
  const raw = draft.value.workspaceDomain.trim()
  if (!raw) return undefined
  return isValidWorkspaceDomain(raw) ? undefined : t('worker.workspaceDomainInvalid')
})
const domainExample = computed(() => {
  const raw = draft.value.workspaceDomain.trim().toLowerCase()
  return raw ? `${draft.value.workspaceScheme}://<id>.${raw}` : ''
})

const defaultTrustedHops = computed(() => (draft.value.exposureMode === 'ingress' ? 1 : 0))

const replicaOptions = computed(() => [
  {
    id: 'single' as ReplicaMode,
    title: t('worker.replicasSingle'),
    hint: t('worker.replicasSingleHint'),
  },
  {
    id: 'ha' as ReplicaMode,
    title: t('worker.replicasHa'),
    hint: t('worker.replicasHaHint'),
  },
  {
    id: 'custom' as ReplicaMode,
    title: t('worker.replicasCustom'),
    hint: t('worker.replicasCustomHint'),
  },
])

const controlPlaneTlsOptions = computed(() => [
  {
    id: 'trusted' as ControlPlaneTlsMode,
    title: t('worker.tlsTrusted'),
    hint: t('worker.tlsTrustedHint'),
  },
  {
    id: 'custom_pem' as ControlPlaneTlsMode,
    title: t('worker.tlsCustomPem'),
    hint: t('worker.tlsCustomPemHint'),
  },
  {
    id: 'existing_secret' as ControlPlaneTlsMode,
    title: t('worker.tlsExistingSecret'),
    hint: t('worker.tlsExistingSecretHint'),
  },
  {
    id: 'insecure' as ControlPlaneTlsMode,
    title: t('worker.tlsInsecure'),
    hint: t('worker.tlsInsecureHint'),
  },
])

const kubeletTlsChoice = computed<string>({
  get: () => (draft.value.kubeletInsecureTls ? 'self_signed' : 'verified'),
  set: (value) => {
    draft.value.kubeletInsecureTls = value === 'self_signed'
  },
})

const kubeletTlsOptions = computed(() => [
  {
    id: 'verified',
    title: t('worker.kubeletVerified'),
    hint: t('worker.kubeletVerifiedHint'),
  },
  {
    id: 'self_signed',
    title: t('worker.kubeletSelfSigned'),
    hint: t('worker.kubeletSelfSignedHint'),
  },
])

const exposureOptions = computed(() =>
  EXPOSURE_MODES.map((mode) => ({
    id: mode,
    title: t(`worker.exposure.${mode}`),
    hint: t(`worker.exposure.${mode}Hint`),
  })),
)

const ingressPresetOptions = computed(() =>
  INGRESS_PRESETS.map((preset) => ({
    id: preset,
    title: t(`worker.presets.${preset}`),
    hint: t(`worker.presets.${preset}Hint`),
  })),
)

const schemeOptions = computed(() =>
  WORKSPACE_SCHEMES.map((scheme) => ({
    id: scheme,
    title: t(`worker.schemes.${scheme}`),
    hint: t(`worker.schemes.${scheme}Hint`),
  })),
)

const artifactTabs = computed(() => [
  { value: 'helm', label: t('worker.installHelm') },
  { value: 'values', label: t('worker.installValues') },
  { value: 'kubectl', label: t('worker.installKubectl') },
])

function selectIngressPreset(value: string | undefined) {
  if (!value) return
  const preset = value as IngressPreset
  applyIngressPreset(draft.value, preset)
  if (Object.keys(draft.value.ingressAnnotations).length > 0) {
    annotationsOpen.value = true
  }
}

function addGatewayCidr(cidr: string) {
  if (!draft.value.gatewayFrom.includes(cidr)) {
    draft.value.gatewayFrom = [...draft.value.gatewayFrom, cidr]
  }
}

const statuses = computed(() =>
  checklistStatuses(draft.value, isEdit.value ? 'edit' : 'create', artifacts.value, dirty.value),
)

const stepItems = computed(() => [
  { id: 'step-1', num: 1, label: t('worker.steps.identity'), status: statuses.value[0] },
  { id: 'step-2', num: 2, label: t('worker.steps.runtime'), status: statuses.value[1] },
  { id: 'step-3', num: 3, label: t('worker.steps.exposure'), status: statuses.value[2] },
  { id: 'step-4', num: 4, label: t('worker.steps.domain'), status: statuses.value[3] },
  { id: 'step-5', num: 5, label: t('worker.steps.artifacts'), status: statuses.value[4] },
])

function statusBadgeVariant(status: StepStatus): 'soft' | 'warning' | 'muted' {
  if (status === 'complete') return 'soft'
  if (status === 'attention') return 'warning'
  return 'muted'
}

const canEnroll = computed(() => {
  const name = draft.value.name.trim()
  if (!name || violation(name, rules.label)) return false
  if (!isValidWorkspaceDomain(draft.value.workspaceDomain)) return false
  if (draft.value.releaseNamespace.trim() && violation(draft.value.releaseNamespace, rules.label))
    return false
  if (
    draft.value.workspaceNamespace.trim() &&
    violation(draft.value.workspaceNamespace, rules.label)
  )
    return false
  return true
})

const canSaveEdit = computed(() => {
  if (!isEdit.value || !worker.value || !dirty.value) return false
  if (draft.value.workspaceDomain.trim() && !isValidWorkspaceDomain(draft.value.workspaceDomain))
    return false
  if (draft.value.releaseNamespace.trim() && violation(draft.value.releaseNamespace, rules.label))
    return false
  if (
    draft.value.workspaceNamespace.trim() &&
    violation(draft.value.workspaceNamespace, rules.label)
  )
    return false
  return true
})

const enrollAction = useAction(
  () =>
    unwrap(
      api.POST('/v1/workers', {
        body: {
          name: draft.value.name.trim(),
          title: draft.value.title.trim(),
          install_config: toInstallConfig(draft.value),
        },
      }),
    ),
  {
    invalidate: ['workers'],
    success: () => t('worker.created'),
  },
)

function submitEnroll() {
  if (!canEnroll.value || enrollAction.isPending.value) return
  enrollAction.mutate(undefined, {
    onSuccess: (created) => {
      setWorkerTokenHandoff({
        workerId: created.worker.id,
        token: created.token,
        artifacts: created.artifacts,
      })
      bypassingGuard = true
      void router.replace({ name: 'worker-install', params: { id: created.worker.id } })
    },
  })
}

const saveAction = useAction(
  async () => {
    const rendered = await unwrap(
      api.POST('/v1/workers/{worker_id}/install', {
        params: { path: { worker_id: workerId.value } },
        body: {
          install_config: toInstallConfig(draft.value),
          save: true,
          token: activeToken.value || undefined,
        },
      }),
    )
    const trimmedTitle = draft.value.title.trim()
    if (worker.value && trimmedTitle !== worker.value.title) {
      await unwrap(
        api.PATCH('/v1/workers/{worker_id}', {
          params: { path: { worker_id: workerId.value } },
          body: { title: trimmedTitle },
        }),
      )
    }
    return rendered
  },
  {
    invalidate: ['workers'],
    success: () => t('worker.configSaved'),
  },
)

function submitSave() {
  if (!canSaveEdit.value || saveAction.isPending.value) return
  saveAction.mutate(undefined, {
    onSuccess: (rendered) => {
      settle()
      setReadyArtifacts(rendered)
    },
  })
}

function discardChanges() {
  if (!worker.value) return
  draft.value = draftFromWorker(worker.value, artifacts.value?.effective_config)
  settle()
  void fetchPreview(false)
}

const rotateAction = useAction(
  () =>
    unwrap(
      api.POST('/v1/workers/{worker_id}/token', {
        params: { path: { worker_id: workerId.value }, query: { revoke: false } },
      }),
    ),
  {
    invalidate: ['workers'],
    success: () => t('worker.rotated'),
  },
)

async function rotateTokenAndEmbed() {
  const ok = await confirm({
    title: t('worker.rotateAndEmbed'),
    body: t('worker.rotateAndEmbedConfirm'),
    action: t('worker.rotate'),
  })
  if (!ok) return
  rotateAction.mutate(undefined, {
    onSuccess: (rotated) => {
      const wasDirty = dirty.value
      activeToken.value = rotated.token
      if (!wasDirty) {
        setReadyArtifacts(rotated.artifacts)
      } else {
        void fetchPreview(true)
      }
      void nextTick(() => {
        artifactsAnchor.value?.scrollIntoView({ behavior: 'smooth', block: 'start' })
      })
    },
  })
}

const effectiveConfig = computed(() => artifacts.value?.effective_config)
const cspOrigin = computed(() => {
  const domain = effectiveConfig.value?.workspace_domain || draft.value.workspaceDomain.trim()
  const scheme = effectiveConfig.value?.workspace_scheme || draft.value.workspaceScheme
  return domain ? `${scheme}://*.${domain}` : ''
})

const valuesFileName = computed(() => `${effectiveName.value}-values.yaml`)
const manifestFileName = computed(() => `${effectiveName.value}-worker.yaml`)
const valuesHelmCmd = computed(() =>
  valuesFileHelmCommand(
    effectiveName.value,
    effectiveConfig.value?.release_namespace || defaultReleaseNs.value,
    artifacts.value?.helm_command,
  ),
)
const kubectlApplyCmd = computed(() => `kubectl apply -f ${manifestFileName.value}`)

const connectedAgents = computed(
  () => worker.value?.agents.filter((agent) => agent.connected).length ?? 0,
)

function warningClass(code: InstallWarning): string {
  const sev = warningSeverity(code)
  if (sev === 'danger') return 'border-destructive/40 bg-destructive/10 text-destructive'
  if (sev === 'warning') return 'border-warning/40 bg-warning/10'
  return 'border-info/40 bg-info/10'
}

function warningBody(code: InstallWarning): string {
  const domain = effectiveConfig.value?.workspace_domain || draft.value.workspaceDomain.trim()
  return t(`worker.warnings.${code}.body`, {
    origin: cspOrigin.value,
    domain: domain || 'ws.example.com',
  })
}

const dnsTargetKey = computed<ExposureMode>(
  () => (effectiveConfig.value?.exposure_mode as ExposureMode) || draft.value.exposureMode,
)

const trustedHopsInput = computed<string>({
  get: () => (draft.value.trustedHops === null ? '' : String(draft.value.trustedHops)),
  set: (value) => {
    const trimmed = String(value ?? '').trim()
    if (!trimmed) {
      draft.value.trustedHops = null
      return
    }
    const n = Number(trimmed)
    draft.value.trustedHops = Number.isFinite(n) ? n : null
  },
})

const CIDR_QUICK_PICKS = ['0.0.0.0/0', '10.0.0.0/8', '172.16.0.0/12', '192.168.0.0/16'] as const
const CA_PEM_PLACEHOLDER = '-----BEGIN CERTIFICATE-----\n...\n-----END CERTIFICATE-----'
const IMAGE_REGISTRY_PLACEHOLDER = 'registry.internal:5000'
const SECRET_NAME_PLACEHOLDER = 'idekube-worker-token'
const CA_SECRET_PLACEHOLDER = 'idekube-control-plane-ca'
const PULL_SECRET_PLACEHOLDER = 'regcred'
const CA_FILE_NAME = 'ca.crt'
</script>

<template>
  <div class="space-y-5">
    <header class="space-y-2">
      <RouterLink
        :to="isEdit ? { name: 'worker', params: { id: workerId } } : { name: 'workers' }"
        class="text-muted-foreground hover:text-foreground inline-flex items-center gap-1.5 text-sm"
      >
        <ArrowLeft class="size-4" aria-hidden="true" />
        {{
          isEdit
            ? t('worker.backToWorker', { name: worker?.title || worker?.name || t('nav.workers') })
            : t('nav.workers')
        }}
      </RouterLink>
      <div class="flex flex-wrap items-center gap-3">
        <h2 class="truncate text-xl font-semibold">
          {{
            isEdit
              ? `${worker?.title || worker?.name || t('worker.installPageTitle')} · ${t('worker.installPageTitle')}`
              : t('worker.enrollPageTitle')
          }}
        </h2>
        <Badge v-if="worker" :variant="workerStatus(worker).tone">
          {{ t(`worker.${workerStatus(worker).key}`) }}
        </Badge>
        <Badge v-if="worker && !worker.seen_at" variant="warning">
          {{ t('worker.neverConnected') }}
        </Badge>
        <Badge v-if="isEdit && dirty" variant="warning">
          {{ t('worker.unsaved') }}
        </Badge>
      </div>
      <p class="text-muted-foreground max-w-3xl text-sm">
        {{ isEdit ? t('worker.installPageHint') : t('worker.enrollPageHint') }}
      </p>
    </header>

    <State
      v-if="isEdit && workerError"
      :icon="CircleAlert"
      tone="danger"
      :title="t('table.loadFailed')"
      :body="errorText(workerError)"
    >
      <Button variant="outline" @click="refetchWorker()">{{ t('common.retry') }}</Button>
    </State>
    <div
      v-else-if="isEdit && !hydrated"
      class="bg-muted h-72 max-w-4xl animate-pulse rounded-xl"
      aria-busy="true"
    />
    <div
      v-else
      class="grid grid-cols-[minmax(0,1fr)] items-start gap-6 lg:grid-cols-[15rem_minmax(0,1fr)]"
    >
      <aside class="space-y-4 lg:sticky lg:top-20">
        <nav
          :aria-label="t('worker.checklistLabel')"
          class="border-border bg-card space-y-1 rounded-xl border p-3"
        >
          <p class="text-muted-foreground px-2 pb-1 text-xs font-medium uppercase">
            {{ t('worker.checklistLabel') }}
          </p>
          <a
            v-for="item in stepItems"
            :key="item.id"
            :href="`#${item.id}`"
            class="hover:bg-accent flex items-center gap-2.5 rounded-lg px-2 py-2 text-sm transition-colors"
          >
            <CheckCircle2
              v-if="item.status === 'complete'"
              class="text-primary size-4 shrink-0"
              aria-hidden="true"
            />
            <TriangleAlert
              v-else-if="item.status === 'attention'"
              class="text-warning size-4 shrink-0"
              aria-hidden="true"
            />
            <span
              v-else
              class="border-border text-muted-foreground inline-flex size-4 shrink-0 items-center justify-center rounded-full border text-[11px] font-medium tabular-nums"
              aria-hidden="true"
            >
              {{ item.num }}
            </span>
            <span class="min-w-0 flex-1 truncate">{{ item.label }}</span>
          </a>
        </nav>

        <section
          v-if="worker"
          class="border-border bg-card space-y-3 rounded-xl border p-4"
          role="status"
          aria-live="polite"
        >
          <div class="flex items-center justify-between gap-2">
            <h3 class="text-sm font-semibold">{{ t('worker.connectionStatus') }}</h3>
            <Badge :variant="worker.online ? 'soft' : worker.seen_at ? 'muted' : 'warning'">
              {{
                worker.online
                  ? t('worker.connectedAgentsCount', { n: connectedAgents })
                  : worker.seen_at
                    ? t('worker.offline')
                    : t('worker.neverConnected')
              }}
            </Badge>
          </div>
          <div v-if="!worker.seen_at" class="flex items-start gap-2 text-xs">
            <LoaderCircle class="text-warning mt-0.5 size-4 shrink-0 animate-spin" />
            <div class="space-y-1">
              <p class="font-medium">{{ t('worker.waitingForAgent') }}</p>
              <p class="text-muted-foreground">{{ t('worker.waitingForAgentHint') }}</p>
            </div>
          </div>
          <div v-else-if="worker.online" class="space-y-2 text-xs">
            <p class="text-primary flex items-center gap-1.5 font-medium">
              <CheckCircle2 class="size-4 shrink-0" aria-hidden="true" />
              {{ t('worker.connectedNow') }}
            </p>
            <Button
              variant="outline"
              size="sm"
              class="w-full"
              :as="RouterLink"
              :to="{ name: 'worker', params: { id: worker.id } }"
            >
              {{ t('worker.openWorker') }}
            </Button>
          </div>
          <div v-else class="space-y-2 text-xs">
            <p class="text-muted-foreground">{{ t('worker.offlineNotice') }}</p>
            <Button
              variant="outline"
              size="sm"
              class="w-full"
              :as="RouterLink"
              :to="{ name: 'worker', params: { id: worker.id } }"
            >
              {{ t('worker.openWorker') }}
            </Button>
          </div>
        </section>
      </aside>

      <div class="min-w-0 space-y-6">
        <!-- Step 1: Identity & Namespaces -->
        <section
          id="step-1"
          class="border-border bg-card scroll-mt-20 space-y-5 rounded-xl border p-5 sm:p-6"
        >
          <header class="flex flex-wrap items-start justify-between gap-3">
            <div class="space-y-1">
              <h3 class="text-base font-semibold">{{ t('worker.step1Title') }}</h3>
              <p class="text-muted-foreground text-sm">{{ t('worker.step1Hint') }}</p>
            </div>
            <Badge :variant="statusBadgeVariant(statuses[0])">
              {{ t(`worker.stepStatus.${statuses[0]}`) }}
            </Badge>
          </header>

          <div class="grid gap-4 sm:grid-cols-2">
            <FormField
              :label="t('worker.name')"
              :hint="isEdit ? t('worker.nameLocked') : t('worker.nameHint')"
              :required="!isEdit"
            >
              <CheckedInput
                v-if="!isEdit"
                v-model="draft.name"
                required
                :rule="rules.label"
                class="font-mono"
                autocomplete="off"
              />
              <Input v-else :model-value="draft.name" disabled class="font-mono" />
            </FormField>

            <FormField :label="t('worker.title')" :hint="t('worker.titleHint')">
              <Input v-model="draft.title" maxlength="128" />
            </FormField>
          </div>

          <div class="grid gap-4 sm:grid-cols-2">
            <FormField
              :label="t('worker.releaseNamespace')"
              :hint="t('worker.releaseNamespaceHint', { name: defaultReleaseNs })"
            >
              <CheckedInput
                v-model="draft.releaseNamespace"
                :rule="rules.label"
                :placeholder="defaultReleaseNs"
                class="font-mono"
                autocomplete="off"
              />
            </FormField>

            <FormField
              :label="t('worker.workspaceNamespace')"
              :hint="t('worker.workspaceNamespaceHint', { name: defaultWorkspaceNs })"
            >
              <CheckedInput
                v-model="draft.workspaceNamespace"
                :rule="rules.label"
                :placeholder="defaultWorkspaceNs"
                class="font-mono"
                autocomplete="off"
              />
            </FormField>
          </div>

          <FormField :label="t('worker.replicas')">
            <RadioCards
              v-model="draft.replicaMode"
              :label="t('worker.replicas')"
              :options="replicaOptions"
            >
              <template #default="{ option }">
                <span class="font-medium">{{ option.title }}</span>
                <span class="text-muted-foreground text-xs font-normal">{{ option.hint }}</span>
              </template>
            </RadioCards>
          </FormField>

          <FormField
            v-if="draft.replicaMode === 'custom'"
            :label="t('worker.customReplicas')"
            class="max-w-48"
            required
          >
            <Input
              :model-value="draft.customReplicas"
              type="number"
              min="1"
              max="10"
              required
              @update:model-value="
                (v) => (draft.customReplicas = typeof v === 'number' && Number.isFinite(v) ? v : 1)
              "
            />
          </FormField>
        </section>

        <!-- Step 2: Control Plane & Cluster Runtime -->
        <section
          id="step-2"
          class="border-border bg-card scroll-mt-20 space-y-5 rounded-xl border p-5 sm:p-6"
        >
          <header class="flex flex-wrap items-start justify-between gap-3">
            <div class="space-y-1">
              <h3 class="text-base font-semibold">{{ t('worker.step2Title') }}</h3>
              <p class="text-muted-foreground text-sm">{{ t('worker.step2Hint') }}</p>
            </div>
            <Badge :variant="statusBadgeVariant(statuses[1])">
              {{ t(`worker.stepStatus.${statuses[1]}`) }}
            </Badge>
          </header>

          <FormField :label="t('worker.controlPlaneUrl')" :hint="t('worker.controlPlaneUrlHint')">
            <Input
              v-model="draft.controlPlaneUrl"
              type="url"
              class="font-mono text-sm"
              :placeholder="t('worker.controlPlaneUrlPlaceholder')"
              @update:model-value="cpUrlTouched = true"
            />
          </FormField>

          <div
            v-if="cpUrlAlert === 'unset'"
            class="border-destructive/40 bg-destructive/10 text-destructive flex flex-wrap items-start justify-between gap-3 rounded-lg border p-3.5 text-sm"
            role="alert"
          >
            <div class="flex min-w-0 flex-1 items-start gap-2.5">
              <CircleAlert class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
              <div class="space-y-0.5">
                <p class="font-medium">{{ t('worker.warnings.control_plane_unset.title') }}</p>
                <p class="text-xs opacity-90">
                  {{ t('worker.warnings.control_plane_unset.body') }}
                </p>
              </div>
            </div>
            <Button
              v-if="can('settings:read')"
              variant="outline"
              size="sm"
              :as="RouterLink"
              :to="{ name: 'settings', query: { section: 'platform' } }"
            >
              <ExternalLink aria-hidden="true" />{{ t('worker.openPlatformSettings') }}
            </Button>
          </div>
          <div
            v-else-if="cpUrlAlert === 'localhost'"
            class="border-warning/40 bg-warning/10 flex items-start gap-2.5 rounded-lg border p-3.5 text-sm"
            role="note"
          >
            <TriangleAlert class="text-warning mt-0.5 size-4 shrink-0" aria-hidden="true" />
            <div class="space-y-0.5">
              <p class="font-medium">{{ t('worker.warnings.control_plane_localhost.title') }}</p>
              <p class="text-muted-foreground text-xs">
                {{ t('worker.warnings.control_plane_localhost.body') }}
              </p>
            </div>
          </div>
          <div
            v-else-if="cpUrlAlert === 'http'"
            class="border-warning/40 bg-warning/10 flex items-start gap-2.5 rounded-lg border p-3.5 text-sm"
            role="note"
          >
            <TriangleAlert class="text-warning mt-0.5 size-4 shrink-0" aria-hidden="true" />
            <div class="space-y-0.5">
              <p class="font-medium">{{ t('worker.warnings.control_plane_http.title') }}</p>
              <p class="text-muted-foreground text-xs">
                {{ t('worker.warnings.control_plane_http.body') }}
              </p>
            </div>
          </div>

          <FormField :label="t('worker.controlPlaneTls')">
            <RadioCards
              v-model="draft.controlPlaneTls"
              :label="t('worker.controlPlaneTls')"
              :options="controlPlaneTlsOptions"
            >
              <template #default="{ option }">
                <span class="font-medium">{{ option.title }}</span>
                <span class="text-muted-foreground text-xs font-normal">{{ option.hint }}</span>
              </template>
            </RadioCards>
          </FormField>

          <FormField
            v-if="draft.controlPlaneTls === 'custom_pem'"
            :label="t('worker.caBundle')"
            :hint="t('worker.caBundleHint')"
          >
            <Textarea
              v-model="draft.caBundle"
              rows="5"
              class="font-mono text-xs"
              :placeholder="CA_PEM_PLACEHOLDER"
            />
          </FormField>

          <FormField
            v-else-if="draft.controlPlaneTls === 'existing_secret'"
            :label="t('worker.existingCaSecret')"
            :hint="t('worker.existingCaSecretHint')"
            class="max-w-md"
          >
            <Input
              v-model="draft.existingCaSecret"
              class="font-mono text-sm"
              :placeholder="CA_SECRET_PLACEHOLDER"
            />
          </FormField>

          <FormField :label="t('worker.kubeletTls')">
            <RadioCards
              v-model="kubeletTlsChoice"
              :label="t('worker.kubeletTls')"
              :options="kubeletTlsOptions"
            >
              <template #default="{ option }">
                <span class="font-medium">{{ option.title }}</span>
                <span class="text-muted-foreground text-xs font-normal">{{ option.hint }}</span>
              </template>
            </RadioCards>
          </FormField>

          <Collapsible v-model:open="runtimeAdvancedOpen">
            <CollapsibleTrigger as-child>
              <Button variant="ghost" size="sm" class="text-muted-foreground -ml-2.5">
                <ChevronRight
                  class="transition-transform"
                  :class="runtimeAdvancedOpen && 'rotate-90'"
                  aria-hidden="true"
                />
                {{ t('worker.runtimeAdvanced') }}
              </Button>
            </CollapsibleTrigger>
            <CollapsibleContent class="border-border mt-3 space-y-4 border-l pl-4">
              <div class="grid gap-4 sm:grid-cols-2">
                <FormField :label="t('worker.imageRegistry')" :hint="t('worker.imageRegistryHint')">
                  <Input
                    v-model="draft.imageRegistry"
                    class="font-mono text-sm"
                    :placeholder="IMAGE_REGISTRY_PLACEHOLDER"
                  />
                </FormField>
                <FormField
                  :label="t('worker.imagePullSecret')"
                  :hint="t('worker.imagePullSecretHint')"
                >
                  <Input
                    v-model="draft.imagePullSecret"
                    class="font-mono text-sm"
                    :placeholder="PULL_SECRET_PLACEHOLDER"
                  />
                </FormField>
              </div>
              <FormField
                :label="t('worker.existingSecret')"
                :hint="t('worker.existingSecretHint')"
                class="max-w-md"
              >
                <Input
                  v-model="draft.existingSecret"
                  class="font-mono text-sm"
                  :placeholder="SECRET_NAME_PLACEHOLDER"
                />
              </FormField>
            </CollapsibleContent>
          </Collapsible>
        </section>

        <!-- Step 3: Workspace Exposure Mode -->
        <section
          id="step-3"
          class="border-border bg-card scroll-mt-20 space-y-5 rounded-xl border p-5 sm:p-6"
        >
          <header class="flex flex-wrap items-start justify-between gap-3">
            <div class="space-y-1">
              <h3 class="text-base font-semibold">{{ t('worker.step3Title') }}</h3>
              <p class="text-muted-foreground text-sm">{{ t('worker.step3Hint') }}</p>
            </div>
            <Badge :variant="statusBadgeVariant(statuses[2])">
              {{ t(`worker.stepStatus.${statuses[2]}`) }}
            </Badge>
          </header>

          <FormField :label="t('worker.exposureMode')">
            <RadioCards
              v-model="draft.exposureMode"
              :label="t('worker.exposureMode')"
              :options="exposureOptions"
            >
              <template #default="{ option }">
                <span class="font-medium">{{ option.title }}</span>
                <span class="text-muted-foreground text-xs font-normal">{{ option.hint }}</span>
              </template>
            </RadioCards>
          </FormField>

          <template v-if="draft.exposureMode === 'ingress'">
            <FormField :label="t('worker.ingressPreset')">
              <RadioCards
                :model-value="draft.ingressPreset"
                :label="t('worker.ingressPreset')"
                :options="ingressPresetOptions"
                @update:model-value="selectIngressPreset"
              >
                <template #default="{ option }">
                  <span class="font-medium">{{ option.title }}</span>
                  <span class="text-muted-foreground text-xs font-normal">{{ option.hint }}</span>
                </template>
              </RadioCards>
            </FormField>

            <FormField
              v-if="draft.ingressPreset !== 'cluster_default'"
              :label="t('worker.ingressClass')"
              :hint="t('worker.ingressClassHint')"
              :required="draft.ingressPreset === 'custom'"
              class="max-w-md"
            >
              <Input
                v-model="draft.ingressClass"
                class="font-mono text-sm"
                :required="draft.ingressPreset === 'custom'"
              />
            </FormField>

            <Collapsible v-model:open="annotationsOpen">
              <CollapsibleTrigger as-child>
                <Button variant="ghost" size="sm" class="text-muted-foreground -ml-2.5">
                  <ChevronRight
                    class="transition-transform"
                    :class="annotationsOpen && 'rotate-90'"
                    aria-hidden="true"
                  />
                  {{ t('worker.ingressAnnotations') }}
                </Button>
              </CollapsibleTrigger>
              <CollapsibleContent class="border-border mt-3 space-y-2 border-l pl-4">
                <p class="text-muted-foreground text-xs">
                  {{ t('worker.ingressAnnotationsHint') }}
                </p>
                <EntriesEditor
                  v-model="draft.ingressAnnotations"
                  pairs
                  :label="t('worker.ingressAnnotations')"
                />
              </CollapsibleContent>
            </Collapsible>
          </template>

          <div
            class="border-border bg-muted/30 flex items-start justify-between gap-4 rounded-lg border p-4"
          >
            <div class="space-y-0.5">
              <p class="text-sm font-medium">{{ t('worker.networkPolicy') }}</p>
              <p class="text-muted-foreground text-xs">{{ t('worker.networkPolicyHint') }}</p>
            </div>
            <Switch
              :model-value="draft.networkPolicyEnabled"
              :aria-label="t('worker.networkPolicy')"
              @update:model-value="draft.networkPolicyEnabled = Boolean($event)"
            />
          </div>

          <template v-if="draft.exposureMode === 'ingress' && draft.networkPolicyEnabled">
            <FormField
              :label="t('worker.ingressNamespace')"
              :hint="t('worker.ingressNamespaceHint')"
            >
              <CheckedInput
                v-model="draft.ingressNamespace"
                :rule="rules.label"
                class="max-w-md font-mono text-sm"
                autocomplete="off"
              />
              <div class="mt-2 flex flex-wrap gap-1.5">
                <Button
                  v-for="presetNs in INGRESS_NAMESPACE_PRESETS"
                  :key="presetNs || 'any'"
                  type="button"
                  size="xs"
                  :variant="draft.ingressNamespace === presetNs ? 'secondary' : 'outline'"
                  @click="draft.ingressNamespace = presetNs"
                >
                  {{ presetNs || t('worker.ingressNamespaceAny') }}
                </Button>
              </div>
            </FormField>
          </template>

          <template v-if="draft.exposureMode !== 'ingress'">
            <FormField
              v-if="draft.networkPolicyEnabled"
              :label="t('worker.gatewayFrom')"
              :hint="t('worker.gatewayFromHint')"
            >
              <div class="mb-2 flex flex-wrap gap-1.5">
                <Button
                  v-for="cidr in CIDR_QUICK_PICKS"
                  :key="cidr"
                  type="button"
                  size="xs"
                  :variant="draft.gatewayFrom.includes(cidr) ? 'secondary' : 'outline'"
                  @click="addGatewayCidr(cidr)"
                >
                  {{ cidr }}
                </Button>
              </div>
              <EntriesEditor v-model="draft.gatewayFrom" :label="t('worker.gatewayFrom')" />
            </FormField>
          </template>

          <FormField
            :label="t('worker.trustedHops')"
            :hint="t('worker.trustedHopsHint', { count: defaultTrustedHops })"
            class="max-w-xs"
          >
            <Input
              v-model="trustedHopsInput"
              type="number"
              min="0"
              max="10"
              :placeholder="String(defaultTrustedHops)"
            />
          </FormField>
        </section>

        <!-- Step 4: Workspace Domain & TLS -->
        <section
          id="step-4"
          class="border-border bg-card scroll-mt-20 space-y-5 rounded-xl border p-5 sm:p-6"
        >
          <header class="flex flex-wrap items-start justify-between gap-3">
            <div class="space-y-1">
              <h3 class="text-base font-semibold">{{ t('worker.step4Title') }}</h3>
              <p class="text-muted-foreground text-sm">{{ t('worker.step4Hint') }}</p>
            </div>
            <Badge :variant="statusBadgeVariant(statuses[3])">
              {{ t(`worker.stepStatus.${statuses[3]}`) }}
            </Badge>
          </header>

          <FormField
            :label="t('worker.workspaceDomain')"
            :hint="t('worker.workspaceDomainHint')"
            :error="domainError"
            required
          >
            <Input
              v-model="draft.workspaceDomain"
              class="max-w-md font-mono text-sm"
              :placeholder="t('worker.workspaceDomainPlaceholder')"
              autocomplete="off"
              required
            />
            <p v-if="domainExample && !domainError" class="text-muted-foreground font-mono text-xs">
              {{ t('worker.workspaceDomainPreview', { example: domainExample }) }}
            </p>
          </FormField>

          <FormField :label="t('worker.workspaceScheme')">
            <RadioCards
              v-model="draft.workspaceScheme"
              :label="t('worker.workspaceScheme')"
              :options="schemeOptions"
            >
              <template #default="{ option }">
                <span class="font-medium">{{ option.title }}</span>
                <span class="text-muted-foreground text-xs font-normal">{{ option.hint }}</span>
              </template>
            </RadioCards>
          </FormField>

          <FormField
            v-if="draft.workspaceScheme === 'https'"
            :label="t('worker.tlsSecret')"
            :hint="
              draft.workspaceDomain.trim()
                ? t('worker.tlsSecretHint', {
                    ns: draft.releaseNamespace.trim() || defaultReleaseNs,
                    domain: draft.workspaceDomain.trim().toLowerCase(),
                  })
                : t('worker.tlsSecretHintGeneric', {
                    ns: draft.releaseNamespace.trim() || defaultReleaseNs,
                  })
            "
            class="max-w-md"
          >
            <Input
              v-model="draft.tlsSecret"
              class="font-mono text-sm"
              :placeholder="t('worker.tlsSecretPlaceholder')"
              autocomplete="off"
            />
          </FormField>
        </section>

        <!-- Step 5: Save & Generated Install Artifacts -->
        <section
          id="step-5"
          ref="artifactsAnchor"
          class="border-border bg-card scroll-mt-20 space-y-5 rounded-xl border p-5 sm:p-6"
        >
          <header class="flex flex-wrap items-start justify-between gap-3">
            <div class="space-y-1">
              <h3 class="text-base font-semibold">{{ t('worker.step5Title') }}</h3>
              <p class="text-muted-foreground text-sm">
                {{ isEdit ? t('worker.step5HintEdit') : t('worker.step5HintCreate') }}
              </p>
            </div>
            <div class="flex items-center gap-2">
              <span
                v-if="previewLoading"
                class="text-muted-foreground inline-flex items-center gap-1.5 text-xs"
              >
                <LoaderCircle class="size-3.5 animate-spin" aria-hidden="true" />
                {{ t('worker.previewUpdating') }}
              </span>
              <Badge :variant="statusBadgeVariant(statuses[4])">
                {{ t(`worker.stepStatus.${statuses[4]}`) }}
              </Badge>
            </div>
          </header>

          <!-- Primary Action Bar -->
          <div
            class="border-border bg-muted/30 flex flex-wrap items-center justify-between gap-3 rounded-lg border p-4"
          >
            <template v-if="!isEdit">
              <Button
                :disabled="!canEnroll"
                :loading="enrollAction.isPending.value"
                @click="submitEnroll"
              >
                {{ t('worker.enrollSubmit') }}
              </Button>
              <Button variant="outline" :as="RouterLink" :to="{ name: 'workers' }">
                {{ t('common.cancel') }}
              </Button>
            </template>
            <template v-else>
              <div class="flex flex-wrap items-center gap-2">
                <Button
                  :disabled="!canSaveEdit"
                  :loading="saveAction.isPending.value"
                  @click="submitSave"
                >
                  <Save aria-hidden="true" />{{ t('worker.saveAndRegenerate') }}
                </Button>
                <Button v-if="dirty" variant="outline" @click="discardChanges">
                  {{ t('worker.discard') }}
                </Button>
                <span v-if="dirty" class="text-warning text-xs font-medium">
                  {{ t('worker.unsavedChanges') }}
                </span>
              </div>
              <Button
                v-if="worker && !worker.bootstrapped"
                variant="outline"
                :loading="rotateAction.isPending.value"
                @click="rotateTokenAndEmbed"
              >
                <RefreshCw aria-hidden="true" />{{ t('worker.rotateAndEmbed') }}
              </Button>
            </template>
          </div>

          <!-- One-time secret token banner -->
          <div
            v-if="activeToken"
            class="border-warning/40 bg-warning/10 space-y-3 rounded-xl border p-4"
            role="status"
          >
            <div class="flex items-start gap-2.5">
              <KeyRound class="text-warning mt-0.5 size-4 shrink-0" aria-hidden="true" />
              <div class="min-w-0 flex-1 space-y-1">
                <h4 class="text-sm font-semibold">{{ t('worker.oneTimeTokenTitle') }}</h4>
                <p class="text-muted-foreground text-xs">{{ t('worker.oneTimeTokenBody') }}</p>
                <p
                  v-if="effectiveConfig?.existing_secret"
                  class="text-muted-foreground text-xs font-medium"
                >
                  {{
                    t('worker.oneTimeTokenExistingSecretNote', {
                      secret: effectiveConfig.existing_secret,
                    })
                  }}
                </p>
              </div>
            </div>
            <CopyBlock :text="activeToken" inline secret />
          </div>

          <!-- Preview validation error -->
          <div
            v-if="previewError"
            class="border-destructive/40 bg-destructive/10 text-destructive flex items-start gap-2.5 rounded-lg border p-3.5 text-sm"
            role="alert"
          >
            <ShieldAlert class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
            <div class="space-y-0.5">
              <p class="font-medium">{{ t('worker.previewErrorTitle') }}</p>
              <p class="text-xs">{{ errorText(previewError) }}</p>
            </div>
          </div>

          <!-- Backend warnings & wildcard DNS guidance -->
          <div
            v-if="artifacts && (artifacts.warnings.length || effectiveConfig?.workspace_domain)"
            class="space-y-2.5"
          >
            <div
              v-if="effectiveConfig?.workspace_domain"
              class="border-info/40 bg-info/10 flex items-start gap-2.5 rounded-lg border p-3.5 text-sm"
              role="note"
            >
              <Globe class="text-info mt-0.5 size-4 shrink-0" aria-hidden="true" />
              <div class="min-w-0 flex-1 space-y-0.5">
                <p class="font-medium">{{ t('worker.dnsReminderTitle') }}</p>
                <p class="text-muted-foreground text-xs">
                  {{
                    t('worker.dnsReminderBody', {
                      domain: effectiveConfig.workspace_domain,
                      target: t(`worker.dnsTargets.${dnsTargetKey}`),
                    })
                  }}
                </p>
              </div>
            </div>

            <div
              v-for="code in artifacts.warnings"
              :key="code"
              class="flex flex-col gap-2 rounded-lg border p-3.5 text-sm"
              :class="warningClass(code)"
              :role="warningSeverity(code) === 'danger' ? 'alert' : 'note'"
            >
              <div class="flex flex-wrap items-start justify-between gap-2">
                <div class="flex min-w-0 flex-1 items-start gap-2.5">
                  <CircleAlert
                    v-if="warningSeverity(code) === 'danger'"
                    class="mt-0.5 size-4 shrink-0"
                    aria-hidden="true"
                  />
                  <TriangleAlert
                    v-else-if="warningSeverity(code) === 'warning'"
                    class="text-warning mt-0.5 size-4 shrink-0"
                    aria-hidden="true"
                  />
                  <Info v-else class="text-info mt-0.5 size-4 shrink-0" aria-hidden="true" />
                  <div class="min-w-0 flex-1 space-y-0.5">
                    <p class="font-medium">{{ t(`worker.warnings.${code}.title`) }}</p>
                    <p
                      class="text-xs"
                      :class="
                        warningSeverity(code) === 'danger' ? 'opacity-90' : 'text-muted-foreground'
                      "
                    >
                      {{ warningBody(code) }}
                    </p>
                  </div>
                </div>
                <Button
                  v-if="code === 'control_plane_unset' && can('settings:read')"
                  variant="outline"
                  size="sm"
                  :as="RouterLink"
                  :to="{ name: 'settings', query: { section: 'platform' } }"
                >
                  <ExternalLink aria-hidden="true" />{{ t('worker.openPlatformSettings') }}
                </Button>
              </div>
              <CopyBlock
                v-if="code === 'csp_connect_src_required' && cspOrigin"
                :text="cspOrigin"
                inline
              />
            </div>
          </div>

          <!-- Artifact Tabs -->
          <TabPanels
            v-if="artifacts"
            v-model="artifactTab"
            :tabs="artifactTabs"
            :label="t('worker.installMethod')"
          >
            <template #helm>
              <div class="min-w-0 space-y-3">
                <p class="text-muted-foreground text-xs">{{ t('worker.installHelmHint') }}</p>
                <CopyBlock :text="artifacts.helm_command" />
                <div v-if="effectiveConfig?.ca_bundle" class="space-y-1.5">
                  <p class="text-muted-foreground text-xs">{{ t('worker.caFileHint') }}</p>
                  <CopyBlock
                    :text="effectiveConfig.ca_bundle"
                    :download-name="CA_FILE_NAME"
                    max-height="max-h-36"
                  />
                </div>
              </div>
            </template>

            <template #values>
              <div class="min-w-0 space-y-3">
                <p class="text-muted-foreground text-xs">
                  {{ t('worker.installValuesHint', { file: valuesFileName }) }}
                </p>
                <CopyBlock :text="valuesHelmCmd" />
                <CopyBlock
                  :text="artifacts.values_yaml"
                  :download-name="valuesFileName"
                  max-height="max-h-96"
                />
              </div>
            </template>

            <template #kubectl>
              <div class="min-w-0 space-y-3">
                <p class="text-muted-foreground text-xs">
                  {{ t('worker.installKubectlHint', { file: manifestFileName }) }}
                </p>
                <CopyBlock :text="kubectlApplyCmd" />
                <CopyBlock
                  :text="artifacts.manifest_yaml"
                  :download-name="manifestFileName"
                  max-height="max-h-96"
                />
              </div>
            </template>
          </TabPanels>
          <div
            v-else-if="previewLoading"
            class="bg-muted h-40 animate-pulse rounded-lg"
            aria-busy="true"
          />
        </section>
      </div>
    </div>
  </div>
</template>
