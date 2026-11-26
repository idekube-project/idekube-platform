export default {
  title: 'Git',
  description:
    'Clones repositories into workspaces and lets git use people’s accounts on GitHub, GitLab, Gitea and other hosts.',
  tabs: { git: 'Git' },
  nav: { git: 'Git hosts' },
  accountsHint: 'git uses them to fetch and push from your workspaces.',
  connect: 'Connect {provider}',
  addToken: 'Add a token',
  add: 'Add',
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
    'Cloned into the home directory or a mounted volume when the workspace starts, besides those of its template.',
  find: 'Find a repository',
  noneFound: 'No repository matches.',
  url: 'Repository URL',
  ref: 'Branch or tag',
  dir: 'Directory',
  mountPoint: 'Mount point',
  homeMount: 'Home (~)',
  customPath: 'Custom path',
  customPathPlaceholder: '/mnt/data/repo',
  addByURL: 'Add by URL',
  addRepository: 'Add repository',
  noRepositories: 'No repositories added.',
  repositoryAdded: 'Repository added.',
  repositoryUpdated: 'Repository updated.',
  repositoryRemoved: 'Repository removed. Existing files on disk were kept.',
  clonedOnce: 'Cloned when the workspace first started; what changed since stays.',
  liveCloneHint:
    'New repositories clone into a running workspace without restarting it; existing directories are kept.',
  removeKeepsFiles: 'Removing a repository only stops syncing it and keeps all files on disk.',
  hostsTitle: 'Git host',
  kind: 'Kind',
  kinds: { github: 'GitHub', gitlab: 'GitLab', gitea: 'Gitea' },
  clientID: 'Client ID',
  clientSecret: 'Client secret',
  address: 'Address',
  addressHint: 'Where the host is served, e.g. https://github.com or https://gitlab.example.org.',
  shownAs: 'Shown as',
  name: 'Name',
  nameHint:
    'Lower-case letters, digits and hyphens; it cannot change later. Taken from the address when empty.',
  addHost: 'Add a Git host',
  editHost: 'Edit the Git host',
  hostsSaved: 'Git hosts saved.',
  removeHostTitle: 'Remove {title}?',
  removeHostBody:
    'People can no longer connect through it, and accounts connected through it stop being renewed.',
  noHosts: 'No Git host',
  noHostsBody:
    'Register an OAuth application on GitHub, GitLab or Gitea, then add it here so that people connect their accounts in a click.',
  callbackTitle: 'Callback URL',
  callbackHint: 'Register every OAuth application with this callback URL.',
  externalUnset:
    'The external URL is not set in the platform settings: the address above is where you see this page.',
  register: {
    github:
      'On GitHub: Settings → Developer settings → OAuth Apps. The scopes repo, read:user and user:email are asked.',
    gitlab:
      'On GitLab: user or group settings → Applications, with the scopes read_user, read_api, read_repository and write_repository.',
    gitea:
      'On Gitea: user settings → Applications → OAuth2 applications, as a confidential client. The scopes write:repository and read:user are asked.',
  },
  viaHosts: 'Connect through a host',
  connectedAs: 'Connected as {login} · {date}',
  notConnected: 'Not connected',
  disconnect: 'Disconnect',
  tokens: 'Tokens',
  tokensHint: 'For any other Git host, git signs in with a personal access token.',
  noTokens: 'No token added.',
  connectToPick: 'Connect an account on your profile to pick repositories from a list.',
  cloning: 'Cloning',
  cloned: 'Cloned',
  cloneFailed: 'Clone failed',
  errors: {
    connection_expired: 'The connection expired. Start again.',
    provider_failed: 'The Git host did not answer as expected. Try again later.',
    not_listable: 'Only accounts connected through a provider list their repositories.',
  },
  audit: {
    connect: 'Connected a Git account',
    disconnect: 'Disconnected a Git account',
    repositories_update: 'Updated workspace Git repositories',
  },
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
          'People connect their accounts on them. Register each with {console}/v1/git/callback as its callback.',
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
