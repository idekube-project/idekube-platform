// @vitest-environment jsdom
import { afterEach, describe, expect, test } from 'vitest'
import { resetSessionState } from '@/api/auth'
import { workerInstallArtifactsWarningsValues } from '@/api/schema'
import en from '@/i18n/en'
import fr from '@/i18n/fr'
import zh from '@/i18n/zh'
import {
  NGINX_DEFAULT_ANNOTATIONS,
  applyIngressPreset,
  checklistStatuses,
  clearWorkerTokenHandoffs,
  createDefaultInstallDraft,
  defaultReleaseNamespace,
  defaultWorkspaceNamespace,
  draftFromWorker,
  isValidWorkspaceDomain,
  setWorkerTokenHandoff,
  summarizeInstallConfig,
  takeWorkerTokenHandoff,
  toInstallConfig,
  valuesFileHelmCommand,
  warningSeverity,
} from './workerInstall'

describe('workerInstall helpers', () => {
  afterEach(() => {
    clearWorkerTokenHandoffs()
  })

  test('default draft never defaults to nginx, ingress-nginx, or a placeholder domain', () => {
    const draft = createDefaultInstallDraft()
    expect(draft.exposureMode).toBe('ingress')
    expect(draft.ingressPreset).toBe('cluster_default')
    expect(draft.ingressClass).toBe('')
    expect(draft.ingressNamespace).toBe('')
    expect(draft.ingressAnnotations).toEqual({})
    expect(draft.workspaceDomain).toBe('')
    expect(draft.workspaceScheme).toBe('https')
    expect(draft.networkPolicyEnabled).toBe(true)

    const cfg = toInstallConfig(draft)
    expect(cfg.exposure_mode).toBe('ingress')
    expect(cfg.ingress_preset).toBe('cluster_default')
    expect(cfg.ingress_class).toBeUndefined()
    expect(cfg.ingress_namespace).toBeUndefined()
    expect(cfg.ingress_annotations).toBeUndefined()
    expect(cfg.workspace_domain).toBeUndefined()
    expect(cfg.agent_replicas).toBe(2)
  })

  test('applyIngressPreset switches class cleanly and cleans unmodified nginx defaults', () => {
    const draft = createDefaultInstallDraft()

    applyIngressPreset(draft, 'nginx')
    expect(draft.ingressPreset).toBe('nginx')
    expect(draft.ingressClass).toBe('nginx')
    expect(draft.ingressAnnotations).toEqual(NGINX_DEFAULT_ANNOTATIONS)

    applyIngressPreset(draft, 'traefik')
    expect(draft.ingressPreset).toBe('traefik')
    expect(draft.ingressClass).toBe('traefik')
    expect(draft.ingressAnnotations).toEqual({})

    applyIngressPreset(draft, 'cluster_default')
    expect(draft.ingressClass).toBe('')
    expect(draft.ingressAnnotations).toEqual({})

    // User-customized annotations are preserved when changing presets.
    applyIngressPreset(draft, 'nginx')
    draft.ingressAnnotations['custom.io/flag'] = 'true'
    applyIngressPreset(draft, 'contour')
    expect(draft.ingressClass).toBe('contour')
    expect(draft.ingressAnnotations['custom.io/flag']).toBe('true')
  })

  test('toInstallConfig keeps ca_bundle and existing_ca_secret mutually exclusive', () => {
    const draft = createDefaultInstallDraft()
    draft.caBundle = '-----BEGIN CERTIFICATE-----\nAAA\n-----END CERTIFICATE-----'
    draft.existingCaSecret = 'my-ca-secret'

    draft.controlPlaneTls = 'custom_pem'
    const pemCfg = toInstallConfig(draft)
    expect(pemCfg.ca_bundle).toContain('BEGIN CERTIFICATE')
    expect(pemCfg.existing_ca_secret).toBeUndefined()
    expect(pemCfg.control_plane_insecure).toBeUndefined()

    draft.controlPlaneTls = 'existing_secret'
    const secCfg = toInstallConfig(draft)
    expect(secCfg.existing_ca_secret).toBe('my-ca-secret')
    expect(secCfg.ca_bundle).toBeUndefined()

    draft.controlPlaneTls = 'insecure'
    const insecureCfg = toInstallConfig(draft)
    expect(insecureCfg.control_plane_insecure).toBe(true)
    expect(insecureCfg.ca_bundle).toBeUndefined()
    expect(insecureCfg.existing_ca_secret).toBeUndefined()
  })

  test('toInstallConfig omits ingress fields when exposure mode is non-ingress', () => {
    const draft = createDefaultInstallDraft()
    applyIngressPreset(draft, 'nginx')
    draft.ingressNamespace = 'ingress-nginx'
    draft.exposureMode = 'loadbalancer'
    draft.gatewayFrom = ['10.0.0.0/8', '  ', '192.168.0.0/16']
    draft.trustedHops = 0

    const cfg = toInstallConfig(draft)
    expect(cfg.exposure_mode).toBe('loadbalancer')
    expect(cfg.ingress_preset).toBeUndefined()
    expect(cfg.ingress_class).toBeUndefined()
    expect(cfg.ingress_namespace).toBeUndefined()
    expect(cfg.ingress_annotations).toBeUndefined()
    expect(cfg.gateway_from).toEqual(['10.0.0.0/8', '192.168.0.0/16'])
    expect(cfg.trusted_hops).toBe(0)
  })

  test('draftFromWorker round-trips saved install_config and falls back to live domain', () => {
    const draft = draftFromWorker(
      {
        name: 'gpu-lab',
        title: 'GPU Lab',
        domain: 'ws.gpu.example.com',
        scheme: 'https',
        install_config: {
          release_namespace: 'custom-agent',
          workspace_namespace: 'custom-ws',
          agent_replicas: 3,
          control_plane_url: 'https://cp.example.com',
          existing_ca_secret: 'cp-ca',
          kubelet_insecure_tls: true,
          exposure_mode: 'ingress',
          ingress_preset: 'traefik',
          ingress_class: 'traefik',
          ingress_namespace: 'traefik',
          network_policy_enabled: true,
          workspace_domain: 'ws.gpu.example.com',
          workspace_scheme: 'https',
          tls_secret: 'ws-wildcard-tls',
        },
      },
      undefined,
    )

    expect(draft.name).toBe('gpu-lab')
    expect(draft.title).toBe('GPU Lab')
    expect(draft.replicaMode).toBe('custom')
    expect(draft.customReplicas).toBe(3)
    expect(draft.controlPlaneTls).toBe('existing_secret')
    expect(draft.existingCaSecret).toBe('cp-ca')
    expect(draft.kubeletInsecureTls).toBe(true)
    expect(draft.ingressPreset).toBe('traefik')
    expect(draft.ingressClass).toBe('traefik')
    expect(draft.ingressNamespace).toBe('traefik')
    expect(draft.tlsSecret).toBe('ws-wildcard-tls')

    const legacy = draftFromWorker(
      {
        name: 'legacy',
        title: '',
        domain: 'ws.old.example.com',
        scheme: 'http',
        install_config: {},
      },
      { control_plane_url: 'https://platform.example.com' },
    )
    expect(legacy.workspaceDomain).toBe('ws.old.example.com')
    expect(legacy.workspaceScheme).toBe('http')
    expect(legacy.controlPlaneUrl).toBe('https://platform.example.com')
    expect(legacy.ingressPreset).toBe('cluster_default')
    expect(legacy.ingressClass).toBe('')
  })

  test('token handoff is consumed once and cleared on session reset', () => {
    setWorkerTokenHandoff({ workerId: 'w-1', token: 'idkw_secret_123' })
    expect(takeWorkerTokenHandoff('w-1')?.token).toBe('idkw_secret_123')
    expect(takeWorkerTokenHandoff('w-1')).toBeUndefined()

    setWorkerTokenHandoff({ workerId: 'w-2', token: 'idkw_secret_456' })
    resetSessionState()
    expect(takeWorkerTokenHandoff('w-2')).toBeUndefined()
  })

  test('validates workspace domains and default namespaces accurately', () => {
    expect(isValidWorkspaceDomain('ws.example.com')).toBe(true)
    expect(isValidWorkspaceDomain('ws.gpu-1.example.org')).toBe(true)
    expect(isValidWorkspaceDomain('')).toBe(false)
    expect(isValidWorkspaceDomain('*.ws.example.com')).toBe(false)
    expect(isValidWorkspaceDomain('https://ws.example.com')).toBe(false)
    expect(isValidWorkspaceDomain('10.0.0.1')).toBe(false)

    expect(defaultReleaseNamespace('gpu-lab')).toBe('idekube-gpu-lab')
    expect(defaultWorkspaceNamespace('gpu-lab')).toBe('gpu-lab-workspaces')
  })

  test('valuesFileHelmCommand preserves pinned chart version from backend helm_command', () => {
    const cmd = valuesFileHelmCommand(
      'gpu-lab',
      'idekube-gpu-lab',
      'helm upgrade --install gpu-lab oci://ghcr.io/idekube-project/charts/idekube-worker \\\n  --version 1.2.3 \\\n  --namespace idekube-gpu-lab --create-namespace',
    )
    expect(cmd).toContain('--version 1.2.3')
    expect(cmd).toContain('--namespace idekube-gpu-lab --create-namespace')
    expect(cmd).toContain('-f gpu-lab-values.yaml')
  })

  test('checklistStatuses flags required vs attention vs complete states', () => {
    const draft = createDefaultInstallDraft()
    expect(checklistStatuses(draft, 'create', null, false)).toEqual([
      'incomplete',
      'attention',
      'complete',
      'incomplete',
      'incomplete',
    ])

    draft.name = 'gpu-lab'
    draft.controlPlaneUrl = 'https://idekube.example.com'
    draft.workspaceDomain = 'ws.gpu.example.com'
    draft.tlsSecret = 'ws-tls'
    expect(checklistStatuses(draft, 'create', null, false)).toEqual([
      'complete',
      'complete',
      'complete',
      'complete',
      'attention',
    ])
  })

  test('summarizeInstallConfig computes effective display summary', () => {
    const summary = summarizeInstallConfig({
      name: 'eu-west',
      domain: '',
      scheme: '',
      install_config: {
        exposure_mode: 'loadbalancer',
        workspace_domain: 'ws.eu.example.com',
        workspace_scheme: 'https',
        agent_replicas: 1,
      },
    })
    expect(summary).toEqual({
      exposureMode: 'loadbalancer',
      ingressPreset: 'cluster_default',
      ingressClass: '',
      releaseNamespace: 'idekube-eu-west',
      workspaceNamespace: 'eu-west-workspaces',
      domain: 'ws.eu.example.com',
      scheme: 'https',
      replicas: 1,
      tlsSecret: '',
      hasSavedConfig: true,
    })
  })

  test('every backend warning enum code has a severity and localized copy in en/zh/fr', () => {
    const enWarnings = (en.worker as Record<string, unknown>).warnings as
      Record<string, { title: string; body: string }> | undefined
    const zhWarnings = (zh.worker as Record<string, unknown>).warnings as
      Record<string, { title: string; body: string }> | undefined
    const frWarnings = (fr.worker as Record<string, unknown>).warnings as
      Record<string, { title: string; body: string }> | undefined

    for (const code of workerInstallArtifactsWarningsValues) {
      expect(['danger', 'warning', 'info']).toContain(warningSeverity(code))
      expect(enWarnings?.[code]?.title).toBeTruthy()
      expect(enWarnings?.[code]?.body).toBeTruthy()
      expect(zhWarnings?.[code]?.title).toBeTruthy()
      expect(zhWarnings?.[code]?.body).toBeTruthy()
      expect(frWarnings?.[code]?.title).toBeTruthy()
      expect(frWarnings?.[code]?.body).toBeTruthy()
    }
  })
})
