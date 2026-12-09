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
  hostHintHttps:
    'The HTTPS address of the Git host, e.g. https://git.example.org (without credentials in the URL).',
  username: 'Username',
  tokenLabel: 'Token',
  tokenHint: 'A personal access token allowed to access your repositories.',
  scopeLabel: 'Access scope',
  scopes: {
    rw: 'Read & write',
    ro: 'Read-only',
  },
  tokenAdded: 'Token added.',
  connected: 'Your {provider} account is connected.',
  connectionFailed: 'Could not connect the Git account. Try again.',
  removed: 'The account for {host} is removed.',
  removedRevoked: 'The account for {host} was disconnected and its token was revoked upstream.',
  removedManualRevokeGitea:
    'The account for {host} was disconnected locally. Revoke the OAuth application in Gitea/Forgejo settings to invalidate the token upstream.',
  removedManualRevokeToken:
    'The token for {host} was removed locally. Revoke the personal access token on {host} if it is no longer needed.',
  removedManualRevokeProvider:
    'The account for {host} was removed locally because its provider is no longer configured. Revoke its token directly on {host}.',
  removedForced:
    'The account for {host} was removed locally, but upstream token revocation failed. Revoke the token directly on {host}.',
  removeTitle: 'Remove the account for {host}?',
  removeBody:
    'Workspaces stop using it at once. Supported providers also revoke the token upstream.',
  forceRemoveTitle: 'Could not revoke token on {host}. Remove locally anyway?',
  forceRemoveBody:
    'Upstream revocation failed, so the token may remain active on the Git host until you revoke it there manually.',
  forceRemoveAction: 'Remove locally anyway',
  repositories: 'Repositories',
  repositoriesHint:
    'Cloned into the home directory or a mounted volume when the workspace starts, besides those of its template.',
  find: 'Find a repository',
  noneFound: 'No repository matches.',
  url: 'Repository URL',
  ref: 'Branch or tag',
  dir: 'Directory',
  modeLabel: 'Credential mode',
  modes: {
    rw: 'Read & write',
    ro: 'Read-only (no push)',
    clone_only: 'Clone only (no runtime credentials)',
  },
  shallow: 'Shallow clone (--depth 1)',
  githubRoNotice:
    'GitHub classic OAuth does not offer a private read-only scope: Read-only disables pushes locally, while Clone only removes credentials immediately after cloning.',
  mountPoint: 'Mount point',
  homeMount: 'Home (~)',
  customPath: 'Custom path',
  customPathPlaceholder: '/mnt/data/repo',
  addByURL: 'Add by URL',
  addRepository: 'Add repository',
  accountLabel: 'Git account',
  manageAccounts: 'Manage Git accounts',
  alreadyAdded: 'Added',
  selectedToFill: 'Selected',
  useInForm: 'Select',
  repositoryLimit: 'At most {max} repositories can be added to one workspace.',
  removeRepositoryTitle: 'Remove {repo}?',
  cloneFailureDetails: 'Clone failure details',
  viewTasks: 'Open workspace tasks',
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
  secretKeepHint:
    'A secret is saved. Leave unchanged to keep it, or enter a new value to replace it.',
  address: 'Address',
  addressHint: 'Where the host is served, e.g. https://github.com or https://gitlab.example.org.',
  shownAs: 'Shown as',
  name: 'Name',
  nameHint:
    'Lower-case letters, digits and hyphens; it cannot change later. Taken from the address when empty.',
  nameRequired: 'Enter a name for this Git host.',
  nameDuplicate: 'Another Git host already uses this name.',
  addHost: 'Add a Git host',
  editHost: 'Edit the Git host',
  hostsSaved: 'Git hosts saved.',
  securitySaved: 'Git security setting saved.',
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
  configureExternalURL: 'Configure external URL',
  register: {
    github:
      'On GitHub: Settings → Developer settings → OAuth Apps. The scopes repo, read:user and user:email are asked.',
    gitlab:
      'On GitLab: user or group settings → Applications, with the scopes read_user, read_api, read_repository and write_repository.',
    gitea:
      'On Gitea: user settings → Applications → OAuth2 applications, as a confidential client. The scopes write:repository and read:user are asked.',
  },
  viaHosts: 'Connect through a host',
  noOAuthHosts: 'No OAuth Git hosts are configured yet. You can add personal access tokens below.',
  configureHosts: 'Configure Git hosts',
  connectedAs: 'Connected as {login} · {date}',
  notConnected: 'Not connected',
  disconnect: 'Disconnect',
  tokens: 'Tokens',
  tokensHint: 'For any other Git host, git signs in with a personal access token.',
  tokensHintNoHosts: 'Sign in to any Git host with a personal access token.',
  noTokens: 'No token added.',
  connectToPick: 'Connect an account on your profile to pick repositories from a list.',
  addTokenToClone: 'For private repositories, add a personal access token in your Git accounts.',
  cloning: 'Cloning',
  cloned: 'Cloned',
  cloneFailed: 'Clone failed',
  errors: {
    connection_expired: 'The connection expired. Start again.',
    provider_failed: 'The Git host did not answer as expected. Try again later.',
    not_listable: 'Only accounts connected through a provider list their repositories.',
    git_url_userinfo: "Git URLs must not contain embedded credentials (user:password{'@'}).",
    git_insecure_url:
      'Plain http:// Git URLs are disabled. Use https:// or ask an administrator to enable insecure HTTP.',
    git_revoke_failed:
      'Could not revoke the token on the upstream Git host. Try again or confirm a forced local disconnect.',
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
        allow_insecure_http: 'Allow insecure HTTP URLs',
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
        allow_insecure_http:
          'Allow plain http:// Git hosts and repository URLs. Leave off outside isolated development environments.',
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
