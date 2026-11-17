import type * as Preset from '@docusaurus/preset-classic'
import type { Config } from '@docusaurus/types'
import { themes } from 'prism-react-renderer'

const repo = 'https://github.com/idekube-project/idekube-platform'

const config: Config = {
  title: 'IDEKube Platform',
  tagline: 'Browser-based development workspaces on Kubernetes',
  favicon: 'img/logo.svg',

  url: 'https://idekube-project.github.io',
  baseUrl: '/idekube-platform/',
  organizationName: 'idekube-project',
  projectName: 'idekube-platform',

  onBrokenLinks: 'throw',
  onBrokenAnchors: 'throw',

  i18n: { defaultLocale: 'en', locales: ['en'] },

  markdown: {
    // .md files are CommonMark, so `<id>` and `{code}` in prose need no escaping.
    format: 'detect',
    mermaid: true,
    hooks: { onBrokenMarkdownLinks: 'throw', onBrokenMarkdownImages: 'throw' },
  },
  themes: ['@docusaurus/theme-mermaid'],

  presets: [
    [
      'classic',
      {
        docs: {
          routeBasePath: '/',
          sidebarPath: './sidebars.ts',
          editUrl: `${repo}/edit/main/docs/`,
        },
        blog: false,
        theme: { customCss: './src/css/custom.css' },
      } satisfies Preset.Options,
    ],
  ],

  themeConfig: {
    colorMode: { respectPrefersColorScheme: true },
    navbar: {
      title: 'IDEKube Platform',
      logo: { alt: 'IDEKube', src: 'img/logo.svg' },
      items: [
        { type: 'docSidebar', sidebarId: 'docs', position: 'left', label: 'Documentation' },
        { to: '/api', label: 'API', position: 'left' },
        { href: repo, label: 'GitHub', position: 'right' },
      ],
    },
    footer: {
      links: [
        {
          title: 'Documentation',
          items: [
            { label: 'Getting started', to: '/getting-started/install' },
            { label: 'Administration', to: '/administration/settings' },
            { label: 'Architecture', to: '/architecture/overview' },
          ],
        },
        {
          title: 'Project',
          items: [
            { label: 'Source', href: repo },
            { label: 'Issues', href: `${repo}/issues` },
            { label: 'Releases', href: `${repo}/releases` },
          ],
        },
      ],
      copyright: 'IDEKube Project',
    },
    prism: {
      theme: themes.github,
      darkTheme: themes.dracula,
      additionalLanguages: ['bash', 'yaml', 'json', 'protobuf', 'python'],
    },
  } satisfies Preset.ThemeConfig,
}

export default config
