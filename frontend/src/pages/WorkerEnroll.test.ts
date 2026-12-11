// @vitest-environment jsdom
import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query'
import { afterEach, beforeAll, beforeEach, describe, expect, test, vi } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { createMemoryHistory, createRouter, RouterView } from 'vue-router'
import type { Schemas } from '@/api/client'
import { api } from '@/api/client'
import { TooltipProvider } from '@/components/ui/tooltip'
import { i18n, loadLocale } from '@/i18n'
import en from '@/i18n/en'
import { clearWorkerTokenHandoffs } from '@/lib/workerInstall'
import WorkerEnroll from './WorkerEnroll.vue'

vi.mock('@/composables/me', () => ({
  useMe: () => ({
    can: () => true,
    me: { value: { permissions: ['worker:read', 'worker:manage', 'settings:read'] } },
  }),
}))

function sampleArtifacts(
  overrides: Partial<Schemas['WorkerInstallArtifacts']> = {},
): Schemas['WorkerInstallArtifacts'] {
  return {
    helm_command:
      'helm upgrade --install gpu-lab oci://ghcr.io/idekube-project/charts/idekube-worker \\\n  --version 1.0.0 \\\n  --namespace idekube-gpu-lab --create-namespace',
    values_yaml: 'controlPlane:\n  url: https://cp.example.com\n',
    manifest_yaml: 'apiVersion: v1\nkind: Namespace\nmetadata:\n  name: idekube-gpu-lab\n',
    warnings: ['domain_missing'],
    effective_config: {
      release_namespace: 'idekube-gpu-lab',
      workspace_namespace: 'gpu-lab-workspaces',
      agent_replicas: 2,
      control_plane_url: 'https://cp.example.com',
      exposure_mode: 'ingress',
      ingress_preset: 'cluster_default',
      workspace_scheme: 'https',
      network_policy_enabled: true,
    },
    ...overrides,
  }
}

function sampleWorker(overrides: Partial<Schemas['WorkerOut']> = {}): Schemas['WorkerOut'] {
  return {
    id: '00000000-0000-0000-0000-000000000001',
    name: 'gpu-lab',
    title: 'GPU Lab',
    state: 'active',
    maintenance_reason: '',
    weight: 1,
    token_prefix: 'idkw_abc',
    overrides: {},
    install_config: {
      release_namespace: 'idekube-gpu-lab',
      workspace_namespace: 'gpu-lab-workspaces',
      agent_replicas: 3,
      control_plane_url: 'https://cp.example.com',
      kubelet_insecure_tls: true,
      exposure_mode: 'loadbalancer',
      gateway_from: ['10.0.0.0/8'],
      network_policy_enabled: true,
      workspace_domain: 'ws.gpu.example.com',
      workspace_scheme: 'https',
      tls_secret: 'ws-wildcard-tls',
    },
    bootstrapped: false,
    domain: 'ws.gpu.example.com',
    scheme: 'https',
    agent_version: 'v1.0.0',
    inventory: {
      cpu_m: 8000,
      memory_mb: 16384,
      accelerators: {},
      storage_classes: [],
      fixed_storage_classes: [],
      runtime_classes: [],
      largest_cpu_m: 8000,
      largest_memory_mb: 16384,
      reported_at: '2026-01-01T00:00:00Z',
    },
    capacity: {
      cpu_m: 8000,
      memory_mb: 16384,
      storage_mb: 0,
      accelerators: {},
      capped: false,
    },
    seen_at: null,
    online: false,
    workspaces: 0,
    running: 0,
    volumes: 0,
    allocated: { cpu_m: 0, memory_mb: 0, storage_mb: 0 },
    allocatable: { cpu_m: 8000, memory_mb: 16384, storage_mb: 0 },
    agents: [],
    shortfall: '',
    strangers: [],
    created_at: '2026-01-01T00:00:00Z',
    ...overrides,
  }
}

async function flush() {
  for (let i = 0; i < 6; i++) {
    await Promise.resolve()
    await nextTick()
  }
}

async function mountEnroll(initialPath: string) {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/workers', name: 'workers', component: { render: () => h('div') } },
      { path: '/workers/new', name: 'worker-new', component: WorkerEnroll },
      { path: '/workers/:id', name: 'worker', component: { render: () => h('div') } },
      { path: '/workers/:id/install', name: 'worker-install', component: WorkerEnroll },
      { path: '/settings', name: 'settings', component: { render: () => h('div') } },
    ],
  })
  await router.push(initialPath)
  await router.isReady()

  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  const host = document.createElement('div')
  document.body.appendChild(host)
  const app = createApp({
    render: () =>
      h(TooltipProvider, null, {
        default: () => h(RouterView, { key: router.currentRoute.value.path }),
      }),
  })
  app.use(i18n)
  app.use(router)
  app.use(VueQueryPlugin, { queryClient })
  app.mount(host)
  await flush()

  return {
    host,
    router,
    cleanup: () => {
      app.unmount()
      host.remove()
    },
  }
}

describe('WorkerEnroll page', () => {
  beforeAll(async () => {
    await loadLocale('en')
    Element.prototype.scrollIntoView = vi.fn()
  })

  beforeEach(() => {
    clearWorkerTokenHandoffs()
  })

  afterEach(() => {
    vi.restoreAllMocks()
    clearWorkerTokenHandoffs()
  })

  test('renders full-screen checklist without nginx defaults and enrolls with in-memory token handoff', async () => {
    const worker = sampleWorker()
    const createdArtifacts = sampleArtifacts({
      warnings: ['csp_connect_src_required'],
      effective_config: {
        ...sampleArtifacts().effective_config,
        workspace_domain: 'ws.gpu.example.com',
      },
    })

    const postCalls: { path: string; body?: unknown }[] = []
    vi.spyOn(api, 'POST').mockImplementation(async (path: string, init?: { body?: unknown }) => {
      postCalls.push({ path, body: init?.body })
      if (path === '/v1/workers/install/preview') {
        return { data: sampleArtifacts(), response: new Response() } as never
      }
      if (path === '/v1/workers') {
        return {
          data: { worker, token: 'idkw_one_time_secret', artifacts: createdArtifacts },
          response: new Response(),
        } as never
      }
      if (path === '/v1/workers/{worker_id}/install') {
        return { data: createdArtifacts, response: new Response() } as never
      }
      throw new Error(`unexpected POST ${path}`)
    })
    vi.spyOn(api, 'GET').mockResolvedValue({ data: worker, response: new Response() } as never)

    const { host, router, cleanup } = await mountEnroll('/workers/new')
    try {
      // Full-screen checklist — never a modal dialog.
      expect(host.querySelector('[role="dialog"]')).toBeNull()
      expect(host.querySelector('#step-1')).not.toBeNull()
      expect(host.querySelector('#step-5')).not.toBeNull()

      // Initial preview uses cluster_default with no nginx class or ingress-nginx namespace.
      const previewCall = postCalls.find((c) => c.path === '/v1/workers/install/preview')
      expect(previewCall).toBeDefined()
      const previewBody = previewCall!.body as Schemas['WorkerInstallPreview']
      expect(previewBody.install_config?.exposure_mode).toBe('ingress')
      expect(previewBody.install_config?.ingress_preset).toBe('cluster_default')
      expect(previewBody.install_config?.ingress_class).toBeUndefined()
      expect(previewBody.install_config?.ingress_namespace).toBeUndefined()

      // Control plane URL was pre-filled from effective_config.
      const urlInput = host.querySelector<HTMLInputElement>('input[type="url"]')!
      expect(urlInput.value).toBe('https://cp.example.com')

      // Fill required worker name and wildcard workspace domain.
      const nameInput = host.querySelector<HTMLInputElement>('#step-1 input')!
      nameInput.value = 'gpu-lab'
      nameInput.dispatchEvent(new Event('input', { bubbles: true }))

      const domainInput = host.querySelector<HTMLInputElement>(
        `#step-4 input[placeholder="${en.worker.workspaceDomainPlaceholder}"]`,
      )!
      domainInput.value = 'ws.gpu.example.com'
      domainInput.dispatchEvent(new Event('input', { bubbles: true }))
      await flush()

      const enrollBtn = Array.from(host.querySelectorAll('button')).find((b) =>
        b.textContent?.includes(en.worker.enrollSubmit),
      )!
      expect(enrollBtn.disabled).toBe(false)
      enrollBtn.click()

      // Navigated to /workers/:id/install with NO token in URL query.
      await vi.waitFor(() => {
        expect(router.currentRoute.value.path).toBe(`/workers/${worker.id}/install`)
      })
      await flush()
      expect(router.currentRoute.value.fullPath).not.toContain('idkw_one_time_secret')
      expect(host.textContent).toContain(en.worker.oneTimeTokenTitle)
      expect(host.textContent).toContain(en.worker.warnings.csp_connect_src_required.title)
    } finally {
      cleanup()
    }
  })

  test('loads saved install_config on /workers/:id/install and saves edits without rotating token', async () => {
    const worker = sampleWorker()
    const rendered = sampleArtifacts({
      warnings: [],
      effective_config: worker.install_config,
    })

    const postCalls: { path: string; body?: unknown }[] = []
    vi.spyOn(api, 'GET').mockResolvedValue({ data: worker, response: new Response() } as never)
    vi.spyOn(api, 'POST').mockImplementation(async (path: string, init?: { body?: unknown }) => {
      postCalls.push({ path, body: init?.body })
      if (path === '/v1/workers/{worker_id}/install') {
        return { data: rendered, response: new Response() } as never
      }
      throw new Error(`unexpected POST ${path}`)
    })

    const { host, cleanup } = await mountEnroll(`/workers/${worker.id}/install`)
    try {
      const domainInput = host.querySelector<HTMLInputElement>(
        `#step-4 input[placeholder="${en.worker.workspaceDomainPlaceholder}"]`,
      )!
      expect(domainInput.value).toBe('ws.gpu.example.com')

      // Save button disabled until dirty.
      const saveBtn = () =>
        Array.from(host.querySelectorAll('button')).find((b) =>
          b.textContent?.includes(en.worker.saveAndRegenerate),
        )!
      expect(saveBtn().disabled).toBe(true)

      domainInput.value = 'ws2.gpu.example.com'
      domainInput.dispatchEvent(new Event('input', { bubbles: true }))
      await flush()

      expect(saveBtn().disabled).toBe(false)
      saveBtn().click()
      await flush()

      const saveCall = postCalls.find(
        (c) =>
          c.path === '/v1/workers/{worker_id}/install' &&
          (c.body as Schemas['WorkerInstallRequest'] | undefined)?.save === true,
      )
      expect(saveCall).toBeDefined()
      const body = saveCall!.body as Schemas['WorkerInstallRequest']
      expect(body.install_config?.workspace_domain).toBe('ws2.gpu.example.com')
      expect(body.install_config?.exposure_mode).toBe('loadbalancer')

      // Never touched token rotation endpoint.
      expect(postCalls.some((c) => c.path.includes('/token'))).toBe(false)
    } finally {
      cleanup()
    }
  })
})
