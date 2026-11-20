export default {
  title: 'Git',
  description:
    'Clones repositories into workspaces and lets git use people’s accounts on GitHub, GitLab, Gitea and other hosts.',
  tabs: { git: 'Git' },
  accounts: 'Git accounts',
  accountsHint: 'git uses them to fetch and push from your workspaces.',
  connect: 'Connect {provider}',
  addToken: 'Add a token',
  add: 'Add',
  none: 'No account connected yet.',
  through: 'Connected through {provider}',
  token: 'Token',
  personalOnly:
    'Only workspaces of your personal team use your accounts; workspaces of a team, which others may open, clone public repositories only.',
  host: 'Host',
  hostHint: 'The address of the Git host, e.g. https://git.example.org.',
  username: 'Username',
  tokenLabel: 'Token',
  tokenHint: 'A personal access token allowed to read and write repositories.',
  tokenAdded: 'Token added.',
  connected: 'Your {provider} account is connected.',
  removed: 'The account for {host} is removed.',
  removeTitle: 'Remove the account for {host}?',
  removeBody: 'Workspaces stop using it at once.',
  repositories: 'Repositories',
  repositoriesHint:
    'Cloned into the home directory when the workspace first starts, besides those of its template.',
  find: 'Find a repository',
  noneFound: 'No repository matches.',
  url: 'Repository URL',
  ref: 'Branch or tag',
  dir: 'Directory',
  addByURL: 'Add by URL',
  clonedOnce: 'Cloned when the workspace first started; what changed since stays.',
  errors: {
    connection_expired: 'The connection expired. Start again.',
    provider_failed: 'The Git host did not answer as expected. Try again later.',
    not_listable: 'Only accounts connected through a provider list their repositories.',
  },
  audit: { connect: 'Connected a Git account', disconnect: 'Disconnected a Git account' },
  settings: {
    sections: {
      git: 'Git',
    },
    fields: {
      git: {
        providers: 'Git hosts',
        Provider: {
          name: 'Name',
          kind: 'Kind',
          title: 'Shown as',
          base_url: 'Address',
          client_id: 'Client ID',
          client_secret: 'Client secret',
        },
      },
    },
    hints: {
      git: {
        providers:
          'People connect their accounts on them; register each with <external_url>/v1/git/callback as its callback.',
        Provider: {
          title: 'The name when empty.',
          base_url: 'e.g. https://github.com or https://gitlab.example.org.',
        },
      },
    },
    options: {
      git: {
        Provider: {
          kind: {
            github: 'GitHub',
            gitlab: 'GitLab',
            gitea: 'Gitea',
          },
        },
      },
    },
  },
}
