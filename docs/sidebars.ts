import type { SidebarsConfig } from '@docusaurus/plugin-content-docs'

const sidebars: SidebarsConfig = {
  docs: [
    'introduction',
    {
      type: 'category',
      label: 'Getting started',
      items: ['getting-started/local-cluster', 'getting-started/install', 'getting-started/install-docker', 'getting-started/first-sign-in'],
    },
    {
      type: 'category',
      label: 'Administration',
      items: [
        'administration/settings',
        'administration/users-and-roles',
        'administration/teams',
        'administration/quotas',
        'administration/billing',
        'administration/templates',
        'administration/single-sign-on',
        'administration/security',
        'administration/workers',
        'administration/storage',
        'administration/network',
        'administration/notifications',
        'administration/high-availability',
        'administration/air-gapped',
        'administration/observability',
        'administration/backups',
        'administration/plugins',
      ],
    },
    {
      type: 'category',
      label: 'Plugins',
      items: ['plugins/git', 'plugins/canvas', 'plugins/canvas-quick-start', 'plugins/branding', 'plugins/analysis'],
    },
    {
      type: 'category',
      label: 'Using IDEKube',
      items: [
        'using/workspaces',
        'using/templates',
        'using/account',
        'using/volumes',
        'using/clusters',
        'using/cli',
        'using/mcp',
        'using/tips',
      ],
    },
    {
      type: 'category',
      label: 'Architecture',
      items: [
        'architecture/overview',
        'architecture/reconciliation',
        'architecture/jobs',
        'architecture/worker',
        'architecture/workspace-access',
        'architecture/authorization',
        'architecture/data-model',
      ],
    },
    {
      type: 'category',
      label: 'Development',
      items: ['development/setup', 'development/extending', 'development/plugins', 'development/security', 'development/release'],
    },
    'api',
  ],
}

export default sidebars
