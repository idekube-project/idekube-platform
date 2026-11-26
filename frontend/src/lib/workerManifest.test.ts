import { describe, expect, test } from 'vitest'
import { parseAllDocuments } from 'yaml'
import { renderWorkerManifest } from './workerManifest'

describe('renderWorkerManifest', () => {
  test('renders valid multi-document Kubernetes YAML matching chart defaults', () => {
    const raw = renderWorkerManifest({
      name: 'gpu-lab',
      token: 'idkw_secret_token',
      controlPlaneUrl: 'https://idekube.example.org',
      domain: 'ws.gpu-lab.example.org',
      version: 'v1.5.0',
    })
    const docs = parseAllDocuments(raw)
    expect(docs.every((doc) => doc.errors.length === 0)).toBe(true)

    const objects = docs.map((doc) => doc.toJS() as Record<string, unknown>)
    const kinds = objects.map((obj) => obj.kind)
    expect(kinds).toContain('Namespace')
    expect(kinds).toContain('ServiceAccount')
    expect(kinds).toContain('Secret')
    expect(kinds).toContain('ConfigMap')
    expect(kinds).toContain('Role')
    expect(kinds).toContain('RoleBinding')
    expect(kinds).toContain('ClusterRole')
    expect(kinds).toContain('ClusterRoleBinding')
    expect(kinds).toContain('Service')
    expect(kinds).toContain('Deployment')

    const secret = objects.find((o) => o.kind === 'Secret') as {
      metadata: { name: string; namespace: string }
      stringData: { token: string }
    }
    expect(secret.metadata.name).toBe('gpu-lab-agent')
    expect(secret.metadata.namespace).toBe('idekube-gpu-lab')
    expect(secret.stringData.token).toBe('idkw_secret_token')

    const deployment = objects.find((o) => o.kind === 'Deployment') as {
      spec: {
        template: {
          spec: {
            containers: {
              name: string
              image: string
              env?: { name: string; value?: string }[]
            }[]
          }
        }
      }
    }
    const agent = deployment.spec.template.spec.containers.find((c) => c.name === 'agent')!
    expect(agent.image).toBe('ghcr.io/idekube-project/idekube-platform-agent:v1.5.0')
    expect(agent.env?.find((e) => e.name === 'IDEKUBE_CONTROL_PLANE_URL')?.value).toBe(
      'https://idekube.example.org',
    )
    expect(agent.env?.find((e) => e.name === 'IDEKUBE_DOMAIN')?.value).toBe(
      'ws.gpu-lab.example.org',
    )
    expect(agent.env?.find((e) => e.name === 'IDEKUBE_USAGE')?.value).toBe('true')
    expect(agent.env?.find((e) => e.name === 'IDEKUBE_INSECURE')).toBeUndefined()

    const gateway = deployment.spec.template.spec.containers.find((c) => c.name === 'gateway')!
    expect(gateway.image).toContain('envoyproxy/envoy')

    const workspaceRole = objects.find(
      (o) =>
        o.kind === 'Role' &&
        (o.metadata as { namespace?: string }).namespace === 'gpu-lab-workspaces',
    ) as {
      rules: { apiGroups: string[]; resources: string[]; verbs: string[] }[]
    }
    expect(workspaceRole).toBeDefined()
    const secretsRule = workspaceRole.rules.find((r) => r.resources.includes('secrets'))
    expect(secretsRule).toEqual({
      apiGroups: [''],
      resources: ['secrets'],
      verbs: ['get', 'list', 'watch', 'create', 'update', 'patch', 'delete'],
    })
  })

  test('sets IDEKUBE_INSECURE and http scheme for plain HTTP control plane URL', () => {
    const raw = renderWorkerManifest({
      name: 'dev',
      token: 'idkw_dev',
      controlPlaneUrl: 'http://127.0.0.1:8080',
      domain: '',
      version: 'dev',
    })
    const objects = parseAllDocuments(raw).map((d) => d.toJS() as Record<string, unknown>)
    const deployment = objects.find((o) => o.kind === 'Deployment') as {
      spec: {
        template: {
          spec: {
            containers: { name: string; image: string; env?: { name: string; value?: string }[] }[]
          }
        }
      }
    }
    const agent = deployment.spec.template.spec.containers.find((c) => c.name === 'agent')!
    expect(agent.image).toBe('ghcr.io/idekube-project/idekube-platform-agent:latest')
    expect(agent.env?.find((e) => e.name === 'IDEKUBE_INSECURE')?.value).toBe('true')
    expect(agent.env?.find((e) => e.name === 'IDEKUBE_SCHEME')?.value).toBe('http')
    expect(agent.env?.find((e) => e.name === 'IDEKUBE_DOMAIN')?.value).toBe('ws.example.org')
  })
})
