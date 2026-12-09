import { onSessionReset } from '@/api/auth'
import type { Schemas } from '@/api/client'
import {
  installConfigExposure_modeValues,
  installConfigIngress_presetValues,
  installConfigWorkspace_schemeValues,
} from '@/api/schema'
import { rules, violation } from '@/lib/rules'

export type InstallConfig = Schemas['InstallConfig']
export type WorkerInstallArtifacts = Schemas['WorkerInstallArtifacts']
export type InstallWarning = WorkerInstallArtifacts['warnings'][number]
export type ExposureMode = Exclude<NonNullable<InstallConfig['exposure_mode']>, ''>
export type IngressPreset = Exclude<NonNullable<InstallConfig['ingress_preset']>, ''>
export type WorkspaceScheme = Exclude<NonNullable<InstallConfig['workspace_scheme']>, ''>
export type ReplicaMode = 'single' | 'ha' | 'custom'
export type ControlPlaneTlsMode = 'trusted' | 'custom_pem' | 'existing_secret' | 'insecure'
export type StepStatus = 'complete' | 'attention' | 'incomplete'
export type WarningSeverity = 'danger' | 'warning' | 'info'

export const EXPOSURE_MODES: readonly ExposureMode[] = installConfigExposure_modeValues.filter(
  (v): v is ExposureMode => v !== '',
)

export const INGRESS_PRESETS: readonly IngressPreset[] = installConfigIngress_presetValues.filter(
  (v): v is IngressPreset => v !== '',
)

export const WORKSPACE_SCHEMES: readonly WorkspaceScheme[] =
  installConfigWorkspace_schemeValues.filter((v): v is WorkspaceScheme => v !== '')

export const PRESET_INGRESS_CLASS: Record<Exclude<IngressPreset, 'custom'>, string> = {
  cluster_default: '',
  nginx: 'nginx',
  traefik: 'traefik',
  contour: 'contour',
  alb: 'alb',
}

export const NGINX_DEFAULT_ANNOTATIONS: Readonly<Record<string, string>> = {
  'nginx.ingress.kubernetes.io/proxy-body-size': '0',
  'nginx.ingress.kubernetes.io/proxy-read-timeout': '3600',
  'nginx.ingress.kubernetes.io/proxy-send-timeout': '3600',
}

export const INGRESS_NAMESPACE_PRESETS = ['', 'ingress-nginx', 'traefik', 'kube-system'] as const

export interface WorkerInstallDraft {
  name: string
  title: string
  releaseNamespace: string
  workspaceNamespace: string
  replicaMode: ReplicaMode
  customReplicas: number
  controlPlaneUrl: string
  controlPlaneTls: ControlPlaneTlsMode
  caBundle: string
  existingCaSecret: string
  kubeletInsecureTls: boolean
  imageRegistry: string
  imagePullSecret: string
  existingSecret: string
  exposureMode: ExposureMode
  ingressPreset: IngressPreset
  ingressClass: string
  ingressNamespace: string
  ingressAnnotations: Record<string, string>
  networkPolicyEnabled: boolean
  gatewayFrom: string[]
  trustedHops: number | null
  workspaceDomain: string
  workspaceScheme: WorkspaceScheme
  tlsSecret: string
}

export interface WorkerTokenHandoff {
  workerId: string
  token: string
  artifacts?: WorkerInstallArtifacts
}

// Transient in-memory handoff for one-time worker tokens between enroll/rotate
// and `/workers/:id/install`; never serialized to URLs or web storage, and wiped
// on every session reset or sign-out.
const tokenHandoffs = new Map<string, WorkerTokenHandoff>()

export function setWorkerTokenHandoff(handoff: WorkerTokenHandoff) {
  tokenHandoffs.set(handoff.workerId, handoff)
}

export function takeWorkerTokenHandoff(workerId: string): WorkerTokenHandoff | undefined {
  const found = tokenHandoffs.get(workerId)
  if (found) tokenHandoffs.delete(workerId)
  return found
}

export function clearWorkerTokenHandoffs() {
  tokenHandoffs.clear()
}

onSessionReset(clearWorkerTokenHandoffs)

function clampK8sName(value: string, maxLen: number): string {
  const cut = value.length > maxLen ? value.slice(0, maxLen) : value
  return cut.replace(/-+$/, '')
}

export function defaultReleaseNamespace(name: string): string {
  return clampK8sName(`idekube-${name.trim() || 'worker'}`, 63)
}

export function defaultWorkspaceNamespace(name: string): string {
  return clampK8sName(`${name.trim() || 'worker'}-workspaces`, 63)
}

export function createDefaultInstallDraft(): WorkerInstallDraft {
  return {
    name: '',
    title: '',
    releaseNamespace: '',
    workspaceNamespace: '',
    replicaMode: 'ha',
    customReplicas: 2,
    controlPlaneUrl: '',
    controlPlaneTls: 'trusted',
    caBundle: '',
    existingCaSecret: '',
    kubeletInsecureTls: false,
    imageRegistry: '',
    imagePullSecret: '',
    existingSecret: '',
    exposureMode: 'ingress',
    ingressPreset: 'cluster_default',
    ingressClass: '',
    ingressNamespace: '',
    ingressAnnotations: {},
    networkPolicyEnabled: true,
    gatewayFrom: [],
    trustedHops: null,
    workspaceDomain: '',
    workspaceScheme: 'https',
    tlsSecret: '',
  }
}

export function draftFromWorker(
  worker: Pick<Schemas['WorkerOut'], 'name' | 'title' | 'domain' | 'scheme' | 'install_config'>,
  effective?: InstallConfig,
): WorkerInstallDraft {
  const cfg = worker.install_config ?? {}
  const replicas = cfg.agent_replicas && cfg.agent_replicas > 0 ? cfg.agent_replicas : 2
  const replicaMode: ReplicaMode = replicas === 1 ? 'single' : replicas === 2 ? 'ha' : 'custom'
  const controlPlaneUrl = cfg.control_plane_url || effective?.control_plane_url || ''

  let controlPlaneTls: ControlPlaneTlsMode = 'trusted'
  if (cfg.control_plane_insecure) controlPlaneTls = 'insecure'
  else if (cfg.existing_ca_secret) controlPlaneTls = 'existing_secret'
  else if (cfg.ca_bundle) controlPlaneTls = 'custom_pem'
  else if (controlPlaneUrl.startsWith('http://')) controlPlaneTls = 'insecure'

  const exposureMode: ExposureMode =
    cfg.exposure_mode && EXPOSURE_MODES.includes(cfg.exposure_mode as ExposureMode)
      ? (cfg.exposure_mode as ExposureMode)
      : 'ingress'

  const ingressPreset: IngressPreset =
    cfg.ingress_preset && INGRESS_PRESETS.includes(cfg.ingress_preset as IngressPreset)
      ? (cfg.ingress_preset as IngressPreset)
      : 'cluster_default'

  const rawScheme = cfg.workspace_scheme || worker.scheme || 'https'
  const workspaceScheme: WorkspaceScheme = WORKSPACE_SCHEMES.includes(rawScheme as WorkspaceScheme)
    ? (rawScheme as WorkspaceScheme)
    : 'https'

  const ingressAnnotations =
    cfg.ingress_annotations && Object.keys(cfg.ingress_annotations).length > 0
      ? { ...cfg.ingress_annotations }
      : exposureMode === 'ingress' && ingressPreset === 'nginx'
        ? { ...NGINX_DEFAULT_ANNOTATIONS }
        : {}

  const ingressClass =
    cfg.ingress_class ??
    (exposureMode === 'ingress' && ingressPreset !== 'custom'
      ? PRESET_INGRESS_CLASS[ingressPreset]
      : '')

  return {
    name: worker.name,
    title: worker.title,
    releaseNamespace: cfg.release_namespace ?? '',
    workspaceNamespace: cfg.workspace_namespace ?? '',
    replicaMode,
    customReplicas: replicas,
    controlPlaneUrl,
    controlPlaneTls,
    caBundle: cfg.ca_bundle ?? '',
    existingCaSecret: cfg.existing_ca_secret ?? '',
    kubeletInsecureTls: Boolean(cfg.kubelet_insecure_tls),
    imageRegistry: cfg.image_registry ?? '',
    imagePullSecret: cfg.image_pull_secret ?? '',
    existingSecret: cfg.existing_secret ?? '',
    exposureMode,
    ingressPreset,
    ingressClass,
    ingressNamespace: cfg.ingress_namespace ?? '',
    ingressAnnotations,
    networkPolicyEnabled: cfg.network_policy_enabled ?? true,
    gatewayFrom: [...(cfg.gateway_from ?? [])],
    trustedHops: cfg.trusted_hops ?? null,
    workspaceDomain: cfg.workspace_domain || worker.domain || '',
    workspaceScheme,
    tlsSecret: cfg.tls_secret ?? '',
  }
}

function isExactDefaultNginxAnnotations(annotations: Record<string, string>): boolean {
  const keys = Object.keys(annotations)
  const expected = Object.keys(NGINX_DEFAULT_ANNOTATIONS)
  if (keys.length !== expected.length) return false
  return expected.every((k) => annotations[k] === NGINX_DEFAULT_ANNOTATIONS[k])
}

export function applyIngressPreset(draft: WorkerInstallDraft, preset: IngressPreset) {
  draft.ingressPreset = preset
  if (preset === 'custom') return
  draft.ingressClass = PRESET_INGRESS_CLASS[preset]
  if (preset === 'nginx') {
    if (Object.keys(draft.ingressAnnotations).length === 0) {
      draft.ingressAnnotations = { ...NGINX_DEFAULT_ANNOTATIONS }
    }
  } else if (isExactDefaultNginxAnnotations(draft.ingressAnnotations)) {
    draft.ingressAnnotations = {}
  }
}

export function effectiveAgentReplicas(draft: WorkerInstallDraft): number {
  if (draft.replicaMode === 'single') return 1
  if (draft.replicaMode === 'ha') return 2
  const n = Math.trunc(Number(draft.customReplicas))
  if (!Number.isFinite(n) || n < 1) return 1
  return Math.min(10, n)
}

export function toInstallConfig(draft: WorkerInstallDraft): InstallConfig {
  const cfg: InstallConfig = {
    agent_replicas: effectiveAgentReplicas(draft),
    exposure_mode: draft.exposureMode,
    workspace_scheme: draft.workspaceScheme,
    network_policy_enabled: draft.networkPolicyEnabled,
  }

  const releaseNs = draft.releaseNamespace.trim()
  if (releaseNs) cfg.release_namespace = releaseNs

  const workspaceNs = draft.workspaceNamespace.trim()
  if (workspaceNs) cfg.workspace_namespace = workspaceNs

  const cpUrl = draft.controlPlaneUrl.trim()
  if (cpUrl) cfg.control_plane_url = cpUrl

  if (draft.controlPlaneTls === 'insecure') {
    cfg.control_plane_insecure = true
  } else if (draft.controlPlaneTls === 'custom_pem') {
    const pem = draft.caBundle.trim()
    if (pem) cfg.ca_bundle = pem
  } else if (draft.controlPlaneTls === 'existing_secret') {
    const secret = draft.existingCaSecret.trim()
    if (secret) cfg.existing_ca_secret = secret
  }

  if (draft.kubeletInsecureTls) cfg.kubelet_insecure_tls = true

  const imageRegistry = draft.imageRegistry.trim()
  if (imageRegistry) cfg.image_registry = imageRegistry

  const imagePullSecret = draft.imagePullSecret.trim()
  if (imagePullSecret) cfg.image_pull_secret = imagePullSecret

  const existingSecret = draft.existingSecret.trim()
  if (existingSecret) cfg.existing_secret = existingSecret

  if (draft.exposureMode === 'ingress') {
    cfg.ingress_preset = draft.ingressPreset
    const ingressClass = draft.ingressClass.trim()
    if (draft.ingressPreset !== 'cluster_default' && ingressClass) {
      cfg.ingress_class = ingressClass
    }
    if (draft.networkPolicyEnabled) {
      const ingressNs = draft.ingressNamespace.trim()
      if (ingressNs) cfg.ingress_namespace = ingressNs
    }
    const annotations: Record<string, string> = {}
    for (const [key, value] of Object.entries(draft.ingressAnnotations)) {
      const trimmedKey = key.trim()
      if (trimmedKey) annotations[trimmedKey] = String(value ?? '')
    }
    if (Object.keys(annotations).length > 0) {
      cfg.ingress_annotations = annotations
    }
  } else if (draft.networkPolicyEnabled) {
    const cidrs = draft.gatewayFrom.map((c) => c.trim()).filter(Boolean)
    if (cidrs.length > 0) cfg.gateway_from = cidrs
  }

  if (draft.trustedHops !== null && String(draft.trustedHops) !== '') {
    const hops = Math.trunc(Number(draft.trustedHops))
    if (Number.isFinite(hops) && hops >= 0 && hops <= 10) {
      cfg.trusted_hops = hops
    }
  }

  const domain = draft.workspaceDomain.trim().toLowerCase()
  if (domain) cfg.workspace_domain = domain

  if (draft.workspaceScheme === 'https') {
    const tlsSecret = draft.tlsSecret.trim()
    if (tlsSecret) cfg.tls_secret = tlsSecret
  }

  return cfg
}

const DOMAIN_LABEL_RE = /^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$/
const IPV4_RE = /^\d{1,3}(\.\d{1,3}){3}$/

export function isValidWorkspaceDomain(raw: string): boolean {
  const domain = raw.trim().toLowerCase()
  if (!domain || domain.length > 253) return false
  if (domain.includes(':') || IPV4_RE.test(domain)) return false
  return domain.split('.').every((label) => DOMAIN_LABEL_RE.test(label))
}

export function isLocalhostUrl(raw: string): boolean {
  try {
    const host = new URL(raw).hostname.toLowerCase()
    return (
      host === 'localhost' ||
      host.endsWith('.localhost') ||
      host === '127.0.0.1' ||
      host === '::1' ||
      host === '[::1]' ||
      host === '0.0.0.0'
    )
  } catch {
    return false
  }
}

export function warningSeverity(code: InstallWarning): WarningSeverity {
  switch (code) {
    case 'control_plane_unset':
      return 'danger'
    case 'control_plane_localhost':
    case 'control_plane_http':
    case 'domain_missing':
    case 'tls_secret_missing':
    case 'gateway_unreachable_clusterip':
    case 'gateway_from_missing':
      return 'warning'
    case 'ingress_namespace_missing':
    case 'csp_connect_src_required':
    case 'version_unpinned':
      return 'info'
  }
}

export function checklistStatuses(
  draft: WorkerInstallDraft,
  mode: 'create' | 'edit',
  artifacts: WorkerInstallArtifacts | null,
  dirty: boolean,
): [StepStatus, StepStatus, StepStatus, StepStatus, StepStatus] {
  const warnings = new Set<InstallWarning>(artifacts?.warnings ?? [])

  // Step 1: Identity & namespaces
  let step1: StepStatus = 'complete'
  if (mode === 'create' && (!draft.name.trim() || Boolean(violation(draft.name, rules.label)))) {
    step1 = 'incomplete'
  } else if (
    (draft.releaseNamespace.trim() && Boolean(violation(draft.releaseNamespace, rules.label))) ||
    (draft.workspaceNamespace.trim() &&
      Boolean(violation(draft.workspaceNamespace, rules.label))) ||
    (draft.replicaMode === 'custom' &&
      (!Number.isFinite(Number(draft.customReplicas)) ||
        Number(draft.customReplicas) < 1 ||
        Number(draft.customReplicas) > 10))
  ) {
    step1 = 'attention'
  }

  // Step 2: Control plane & runtime
  const effectiveUrl =
    draft.controlPlaneUrl.trim() || artifacts?.effective_config.control_plane_url || ''
  let step2: StepStatus = 'complete'
  if (!effectiveUrl || warnings.has('control_plane_unset')) {
    step2 = 'attention'
  } else if (
    warnings.has('control_plane_localhost') ||
    warnings.has('control_plane_http') ||
    draft.controlPlaneTls === 'insecure' ||
    (draft.controlPlaneTls === 'custom_pem' && !draft.caBundle.trim()) ||
    (draft.controlPlaneTls === 'existing_secret' && !draft.existingCaSecret.trim())
  ) {
    step2 = 'attention'
  }

  // Step 3: Workspace exposure
  let step3: StepStatus = 'complete'
  if (
    (draft.exposureMode === 'ingress' &&
      draft.ingressPreset === 'custom' &&
      !draft.ingressClass.trim()) ||
    (draft.exposureMode === 'ingress' &&
      draft.ingressNamespace.trim() &&
      Boolean(violation(draft.ingressNamespace, rules.label))) ||
    warnings.has('gateway_unreachable_clusterip') ||
    warnings.has('gateway_from_missing')
  ) {
    step3 = 'attention'
  }

  // Step 4: Domain & TLS
  let step4: StepStatus = 'complete'
  if (!draft.workspaceDomain.trim() || !isValidWorkspaceDomain(draft.workspaceDomain)) {
    step4 = 'incomplete'
  } else if (
    warnings.has('tls_secret_missing') ||
    draft.workspaceScheme === 'http' ||
    (draft.workspaceScheme === 'https' && !draft.tlsSecret.trim())
  ) {
    step4 = 'attention'
  }

  // Step 5: Save & artifacts
  let step5: StepStatus = 'incomplete'
  if (mode === 'edit') {
    step5 = dirty ? 'attention' : artifacts ? 'complete' : 'incomplete'
  } else if (step1 === 'complete' && step4 !== 'incomplete') {
    step5 = 'attention'
  }

  return [step1, step2, step3, step4, step5]
}

const HELM_VERSION_RE = /--version\s+(\S+)/

export function valuesFileHelmCommand(
  workerName: string,
  releaseNamespace: string,
  renderedHelmCommand?: string,
): string {
  const name = workerName.trim() || 'worker'
  const ns = releaseNamespace.trim() || defaultReleaseNamespace(name)
  const versionMatch = renderedHelmCommand?.match(HELM_VERSION_RE)
  const lines = [
    `helm upgrade --install ${name} oci://ghcr.io/idekube-project/charts/idekube-worker`,
    ...(versionMatch ? [`  --version ${versionMatch[1]}`] : []),
    `  --namespace ${ns} --create-namespace`,
    `  -f ${name}-values.yaml`,
  ]
  return lines.join(' \\\n')
}

export function summarizeInstallConfig(
  worker: Pick<Schemas['WorkerOut'], 'name' | 'domain' | 'scheme' | 'install_config'>,
) {
  const cfg = worker.install_config ?? {}
  const exposureMode: ExposureMode =
    cfg.exposure_mode && EXPOSURE_MODES.includes(cfg.exposure_mode as ExposureMode)
      ? (cfg.exposure_mode as ExposureMode)
      : 'ingress'
  const ingressPreset: IngressPreset =
    cfg.ingress_preset && INGRESS_PRESETS.includes(cfg.ingress_preset as IngressPreset)
      ? (cfg.ingress_preset as IngressPreset)
      : 'cluster_default'
  const ingressClass =
    exposureMode === 'ingress'
      ? cfg.ingress_class || (ingressPreset !== 'custom' ? PRESET_INGRESS_CLASS[ingressPreset] : '')
      : ''
  const domain = cfg.workspace_domain || worker.domain || ''
  const scheme = cfg.workspace_scheme || worker.scheme || 'https'
  return {
    exposureMode,
    ingressPreset,
    ingressClass,
    releaseNamespace: cfg.release_namespace || defaultReleaseNamespace(worker.name),
    workspaceNamespace: cfg.workspace_namespace || defaultWorkspaceNamespace(worker.name),
    domain,
    scheme,
    replicas: cfg.agent_replicas && cfg.agent_replicas > 0 ? cfg.agent_replicas : 2,
    tlsSecret: cfg.tls_secret || '',
    hasSavedConfig: Object.keys(cfg).length > 0,
  }
}
