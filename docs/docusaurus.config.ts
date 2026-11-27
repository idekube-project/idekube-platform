import type * as Preset from '@docusaurus/preset-classic'
import type { Config } from '@docusaurus/types'
import { themes } from 'prism-react-renderer'
import translations from './src/remark/translations'

const repo = 'https://github.com/idekube-project/idekube-platform'

const config: Config = {
  title: 'IDEKube Platform',
  tagline: 'Browser-based development workspaces on Kubernetes',
  favicon: 'img/logo.svg',

  url: 'https://docs.idekube.io',
  baseUrl: '/',
  // Pages are folders with an index.html, which Cloudflare serves at /page/.
  trailingSlash: true,

  onBrokenLinks: 'throw',
  onBrokenAnchors: 'throw',

  // The languages of the UI. A page is written in English and translated
  // under i18n/<locale>; one not translated yet shows in English.
  i18n: {
    defaultLocale: 'en',
    locales: ['en', 'zh', 'fr'],
    localeConfigs: {
      en: { label: 'English' },
      zh: { label: '中文', htmlLang: 'zh-Hans' },
      fr: { label: 'Français' },
    },
  },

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
          editLocalizedFiles: true,
          beforeDefaultRemarkPlugins: [translations],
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
        { type: 'localeDropdown', position: 'right' },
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
