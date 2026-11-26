import { stringify } from 'yaml'

export interface WorkerManifestOptions {
  name: string
  token: string
  controlPlaneUrl: string
  domain: string
  version?: string
}

const ENVOY_IMAGE = 'docker.io/envoyproxy/envoy:distroless-v1.40.2'
const AGENT_REPOSITORY = 'ghcr.io/idekube-project/idekube-platform-agent'

function envoyConfig(): string {
  return `node: {id: gateway, cluster: idekube}
admin:
  address: {socket_address: {address: 127.0.0.1, port_value: 9901}}
overload_manager:
  resource_monitors:
    - name: envoy.resource_monitors.global_downstream_max_connections
      typed_config:
        "@type": type.googleapis.com/envoy.extensions.resource_monitors.downstream_connections.v3.DownstreamConnectionsConfig
        max_active_downstream_connections: 50000
stats_config:
  stats_matcher:
    inclusion_list:
      patterns:
        - safe_regex: {regex: '^cluster\\.(ws|side)-[^.]+\\.upstream_cx_(rx|tx)_bytes_total$'}
        - prefix: "server."
dynamic_resources:
  ads_config:
    api_type: DELTA_GRPC
    transport_api_version: V3
    grpc_services: [{envoy_grpc: {cluster_name: agent}}]
  cds_config: {ads: {}, resource_api_version: V3}
static_resources:
  clusters:
    - name: agent
      type: STATIC
      connect_timeout: 1s
      typed_extension_protocol_options:
        envoy.extensions.upstreams.http.v3.HttpProtocolOptions:
          "@type": type.googleapis.com/envoy.extensions.upstreams.http.v3.HttpProtocolOptions
          explicit_http_config: {http2_protocol_options: {}}
      load_assignment:
        cluster_name: agent
        endpoints: [{lb_endpoints: [{endpoint: {address: {socket_address: {address: 127.0.0.1, port_value: 18000}}}}]}]
  listeners:
    - name: http
      address: {socket_address: {address: 0.0.0.0, port_value: 8080}}
      filter_chains:
        - filters:
            - name: envoy.filters.network.http_connection_manager
              typed_config:
                "@type": type.googleapis.com/envoy.extensions.filters.network.http_connection_manager.v3.HttpConnectionManager
                stat_prefix: gateway
                use_remote_address: true
                xff_num_trusted_hops: 0
                normalize_path: true
                merge_slashes: true
                path_with_escaped_slashes_action: UNESCAPE_AND_REDIRECT
                strip_any_host_port: true
                stream_idle_timeout: 3600s
                request_timeout: 0s
                upgrade_configs: [{upgrade_type: websocket}]
                rds:
                  route_config_name: workspaces
                  config_source: {ads: {}, resource_api_version: V3}
                http_filters:
                  - name: envoy.filters.http.cors
                    typed_config: {"@type": type.googleapis.com/envoy.extensions.filters.http.cors.v3.Cors}
                  - name: envoy.filters.http.ext_authz
                    typed_config:
                      "@type": type.googleapis.com/envoy.extensions.filters.http.ext_authz.v3.ExtAuthz
                      transport_api_version: V3
                      failure_mode_allow: false
                      grpc_service: {envoy_grpc: {cluster_name: agent}, timeout: 15s}
                  - name: envoy.filters.http.router
                    typed_config: {"@type": type.googleapis.com/envoy.extensions.filters.http.router.v3.Router}
`
}

/**
 * Renders a standalone multi-document Kubernetes YAML manifest equivalent to
 * installing the idekube-worker Helm chart with its defaults.
 */
export function renderWorkerManifest(options: WorkerManifestOptions): string {
  const release = options.name || 'worker'
  const fullname = `${release.slice(0, 40).replace(/-+$/, '')}-agent`
  const agentNs = `idekube-${release}`
  const workspacesNs = `${release}-workspaces`
  const domain = options.domain || 'ws.example.org'
  const url = options.controlPlaneUrl
  const insecure = url.startsWith('http://')
  const scheme = insecure ? 'http' : 'https'
  const tag = options.version && options.version !== 'dev' ? options.version : 'latest'

  const labels = {
    'app.kubernetes.io/name': 'idekube-worker',
    'app.kubernetes.io/instance': release,
    'app.kubernetes.io/managed-by': 'kubectl',
  }
  const selector = {
    'app.kubernetes.io/name': 'idekube-worker',
    'app.kubernetes.io/instance': release,
    'app.kubernetes.io/component': 'agent',
  }
  const agentLabelsEnv = Object.entries(selector)
    .map(([k, v]) => `${k}=${v}`)
    .join(',')
  const clusterRoleName = `${fullname}-${agentNs}`

  const env: Record<string, unknown>[] = [
    { name: 'IDEKUBE_CONTROL_PLANE_URL', value: url },
    { name: 'IDEKUBE_WORKER_TOKEN_FILE', value: '/etc/idekube/token/token' },
    ...(insecure ? [{ name: 'IDEKUBE_INSECURE', value: 'true' }] : []),
    { name: 'IDEKUBE_INSTANCE', valueFrom: { fieldRef: { fieldPath: 'metadata.uid' } } },
    { name: 'IDEKUBE_MEMORY', value: `${fullname}-memory` },
    { name: 'IDEKUBE_LEASE', value: `${fullname}-leader` },
    { name: 'IDEKUBE_PEERS', value: `${fullname}-headless.${agentNs}.svc.cluster.local:8081` },
    { name: 'IDEKUBE_USAGE', value: 'true' },
    { name: 'IDEKUBE_DEPLOYMENT', value: fullname },
    { name: 'IDEKUBE_NAMESPACE', value: workspacesNs },
    { name: 'IDEKUBE_DOMAIN', value: domain },
    { name: 'IDEKUBE_SCHEME', value: scheme },
    { name: 'IDEKUBE_SIDECAR_URL', value: `http://${fullname}.${agentNs}.svc.cluster.local:8081` },
    { name: 'IDEKUBE_AGENT_NAMESPACE', value: agentNs },
    { name: 'IDEKUBE_AGENT_LABELS', value: agentLabelsEnv },
    { name: 'IDEKUBE_TRUSTED_HOPS', value: '0' },
    { name: 'IDEKUBE_LOG_LEVEL', value: 'INFO' },
    { name: 'IDEKUBE_LOG_JSON', value: 'true' },
  ]

  const docs: Record<string, unknown>[] = [
    {
      apiVersion: 'v1',
      kind: 'Namespace',
      metadata: { name: agentNs, labels },
    },
    {
      apiVersion: 'v1',
      kind: 'Namespace',
      metadata: { name: workspacesNs, labels },
    },
    {
      apiVersion: 'v1',
      kind: 'ServiceAccount',
      metadata: { name: fullname, namespace: agentNs, labels },
    },
    {
      apiVersion: 'v1',
      kind: 'Secret',
      metadata: { name: fullname, namespace: agentNs, labels },
      stringData: { token: options.token },
    },
    {
      apiVersion: 'v1',
      kind: 'ConfigMap',
      metadata: { name: `${fullname}-memory`, namespace: agentNs, labels },
    },
    {
      apiVersion: 'rbac.authorization.k8s.io/v1',
      kind: 'Role',
      metadata: { name: `${fullname}-memory`, namespace: agentNs, labels },
      rules: [
        {
          apiGroups: [''],
          resources: ['configmaps'],
          resourceNames: [`${fullname}-memory`],
          verbs: ['get', 'patch'],
        },
        {
          apiGroups: ['coordination.k8s.io'],
          resources: ['leases'],
          verbs: ['create'],
        },
        {
          apiGroups: ['coordination.k8s.io'],
          resources: ['leases'],
          resourceNames: [`${fullname}-leader`],
          verbs: ['get', 'update'],
        },
        {
          apiGroups: ['apps'],
          resources: ['deployments'],
          resourceNames: [fullname],
          verbs: ['get', 'patch'],
        },
      ],
    },
    {
      apiVersion: 'rbac.authorization.k8s.io/v1',
      kind: 'RoleBinding',
      metadata: { name: `${fullname}-memory`, namespace: agentNs, labels },
      roleRef: {
        apiGroup: 'rbac.authorization.k8s.io',
        kind: 'Role',
        name: `${fullname}-memory`,
      },
      subjects: [{ kind: 'ServiceAccount', name: fullname, namespace: agentNs }],
    },
    {
      apiVersion: 'rbac.authorization.k8s.io/v1',
      kind: 'Role',
      metadata: { name: fullname, namespace: workspacesNs, labels },
      rules: [
        {
          apiGroups: ['apps'],
          resources: ['statefulsets'],
          verbs: ['get', 'list', 'watch', 'create', 'patch', 'delete'],
        },
        {
          apiGroups: ['apps'],
          resources: ['deployments'],
          verbs: ['get', 'list', 'watch', 'create', 'patch', 'delete'],
        },
        {
          apiGroups: [''],
          resources: ['persistentvolumeclaims'],
          verbs: ['get', 'list', 'watch', 'create', 'patch', 'delete'],
        },
        {
          apiGroups: [''],
          resources: ['pods'],
          verbs: ['get', 'list', 'watch', 'patch'],
        },
        {
          apiGroups: [''],
          resources: ['services'],
          verbs: ['get', 'create', 'patch'],
        },
        {
          apiGroups: [''],
          resources: ['secrets'],
          verbs: ['get', 'list', 'watch', 'create', 'update', 'patch', 'delete'],
        },
        {
          apiGroups: ['networking.k8s.io'],
          resources: ['networkpolicies'],
          verbs: ['get', 'list', 'watch', 'create', 'patch', 'delete'],
        },
        {
          apiGroups: ['batch'],
          resources: ['jobs'],
          verbs: ['get', 'create', 'patch', 'delete'],
        },
      ],
    },
    {
      apiVersion: 'rbac.authorization.k8s.io/v1',
      kind: 'RoleBinding',
      metadata: { name: fullname, namespace: workspacesNs, labels },
      roleRef: {
        apiGroup: 'rbac.authorization.k8s.io',
        kind: 'Role',
        name: fullname,
      },
      subjects: [{ kind: 'ServiceAccount', name: fullname, namespace: agentNs }],
    },
    {
      apiVersion: 'rbac.authorization.k8s.io/v1',
      kind: 'ClusterRole',
      metadata: { name: clusterRoleName, labels },
      rules: [
        { apiGroups: [''], resources: ['nodes'], verbs: ['list'] },
        { apiGroups: ['storage.k8s.io'], resources: ['storageclasses'], verbs: ['list'] },
        { apiGroups: ['node.k8s.io'], resources: ['runtimeclasses'], verbs: ['list'] },
        { apiGroups: [''], resources: ['nodes/proxy'], verbs: ['get'] },
      ],
    },
    {
      apiVersion: 'rbac.authorization.k8s.io/v1',
      kind: 'ClusterRoleBinding',
      metadata: { name: clusterRoleName, labels },
      roleRef: {
        apiGroup: 'rbac.authorization.k8s.io',
        kind: 'ClusterRole',
        name: clusterRoleName,
      },
      subjects: [{ kind: 'ServiceAccount', name: fullname, namespace: agentNs }],
    },
    {
      apiVersion: 'v1',
      kind: 'ConfigMap',
      metadata: { name: `${fullname}-gateway`, namespace: agentNs, labels },
      data: { 'envoy.yaml': envoyConfig() },
    },
    {
      apiVersion: 'v1',
      kind: 'Service',
      metadata: { name: fullname, namespace: agentNs, labels },
      spec: {
        selector,
        ports: [{ name: 'http', port: 8081, targetPort: 'http' }],
      },
    },
    {
      apiVersion: 'v1',
      kind: 'Service',
      metadata: { name: `${fullname}-headless`, namespace: agentNs, labels },
      spec: {
        clusterIP: 'None',
        publishNotReadyAddresses: true,
        selector,
        ports: [{ name: 'http', port: 8081, targetPort: 'http' }],
      },
    },
    {
      apiVersion: 'v1',
      kind: 'Service',
      metadata: { name: `${fullname}-gateway`, namespace: agentNs, labels },
      spec: {
        type: 'ClusterIP',
        selector,
        ports: [{ name: 'http', port: 80, targetPort: 'gateway' }],
      },
    },
    {
      apiVersion: 'apps/v1',
      kind: 'Deployment',
      metadata: { name: fullname, namespace: agentNs, labels },
      spec: {
        replicas: 2,
        progressDeadlineSeconds: 300,
        strategy: {
          type: 'RollingUpdate',
          rollingUpdate: { maxUnavailable: 0, maxSurge: 1 },
        },
        selector: { matchLabels: selector },
        template: {
          metadata: {
            labels: selector,
            annotations: {
              'prometheus.io/scrape': 'true',
              'prometheus.io/port': '8081',
              'prometheus.io/path': '/metrics',
            },
          },
          spec: {
            serviceAccountName: fullname,
            terminationGracePeriodSeconds: 30,
            automountServiceAccountToken: false,
            securityContext: { runAsNonRoot: true, runAsUser: 10001 },
            containers: [
              {
                name: 'agent',
                image: `${AGENT_REPOSITORY}:${tag}`,
                imagePullPolicy: 'IfNotPresent',
                env,
                ports: [{ name: 'http', containerPort: 8081 }],
                livenessProbe: { httpGet: { path: '/healthz', port: 'http' } },
                readinessProbe: {
                  httpGet: { path: '/readyz', port: 'http' },
                  periodSeconds: 5,
                },
                resources: { requests: { cpu: '50m', memory: '128Mi' } },
                securityContext: {
                  allowPrivilegeEscalation: false,
                  readOnlyRootFilesystem: true,
                  capabilities: { drop: ['ALL'] },
                },
                volumeMounts: [
                  {
                    name: 'kube-api-access',
                    mountPath: '/var/run/secrets/kubernetes.io/serviceaccount',
                    readOnly: true,
                  },
                  { name: 'token', mountPath: '/etc/idekube/token', readOnly: true },
                ],
              },
              {
                name: 'gateway',
                image: ENVOY_IMAGE,
                imagePullPolicy: 'IfNotPresent',
                args: [
                  '-c',
                  '/etc/envoy/envoy.yaml',
                  '--disable-hot-restart',
                  '--log-level',
                  'warn',
                  '--concurrency',
                  '2',
                ],
                lifecycle: { preStop: { sleep: { seconds: 10 } } },
                ports: [{ name: 'gateway', containerPort: 8080 }],
                readinessProbe: { tcpSocket: { port: 'gateway' }, periodSeconds: 5 },
                resources: { requests: { cpu: '100m', memory: '128Mi' } },
                securityContext: {
                  allowPrivilegeEscalation: false,
                  readOnlyRootFilesystem: true,
                  capabilities: { drop: ['ALL'] },
                },
                volumeMounts: [{ name: 'gateway', mountPath: '/etc/envoy', readOnly: true }],
              },
            ],
            volumes: [
              {
                name: 'token',
                secret: {
                  secretName: fullname,
                  items: [{ key: 'token', path: 'token' }],
                },
              },
              {
                name: 'kube-api-access',
                projected: {
                  sources: [
                    { serviceAccountToken: { path: 'token', expirationSeconds: 3607 } },
                    {
                      configMap: {
                        name: 'kube-root-ca.crt',
                        items: [{ key: 'ca.crt', path: 'ca.crt' }],
                      },
                    },
                    {
                      downwardAPI: {
                        items: [
                          { path: 'namespace', fieldRef: { fieldPath: 'metadata.namespace' } },
                        ],
                      },
                    },
                  ],
                },
              },
              {
                name: 'gateway',
                configMap: { name: `${fullname}-gateway` },
              },
            ],
          },
        },
      },
    },
  ]

  return docs.map((doc) => stringify(doc, { lineWidth: 120 }).trimEnd()).join('\n---\n') + '\n'
}
