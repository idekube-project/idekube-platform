export default {
  title: 'Git',
  description:
    'Clone des dépôts dans les espaces de travail et laisse git utiliser les comptes de chacun sur GitHub, GitLab, Gitea et d’autres hôtes.',
  tabs: { git: 'Git' },
  nav: { git: 'Hébergeurs Git' },
  accountsHint: 'git s’en sert pour récupérer et pousser depuis vos espaces de travail.',
  connect: 'Connecter {provider}',
  addToken: 'Ajouter un jeton',
  add: 'Ajouter',
  personalOnly:
    'Seuls les espaces de travail de votre équipe personnelle utilisent vos comptes ; ceux d’une équipe, que d’autres peuvent ouvrir, ne clonent que des dépôts publics.',
  host: 'Hôte',
  hostHint: 'L’adresse de l’hôte Git, par exemple https://git.example.org.',
  hostHintHttps:
    'L’adresse HTTPS de l’hôte Git, par exemple https://git.example.org (sans identifiants dans l’URL).',
  username: 'Nom d’utilisateur',
  tokenLabel: 'Jeton',
  tokenHint: 'Un jeton d’accès personnel autorisé à accéder à vos dépôts.',
  scopeLabel: 'Portée d’accès',
  scopes: {
    rw: 'Lecture et écriture',
    ro: 'Lecture seule',
  },
  tokenAdded: 'Jeton ajouté.',
  connected: 'Votre compte {provider} est connecté.',
  connectionFailed: 'Impossible de connecter le compte Git. Réessayez.',
  removed: 'Le compte pour {host} est retiré.',
  removedRevoked: 'Le compte pour {host} a été déconnecté et son jeton révoqué en amont.',
  removedManualRevokeGitea:
    'Le compte pour {host} a été déconnecté localement. Révoquez l’application OAuth dans les paramètres Gitea/Forgejo pour invalider le jeton en amont.',
  removedManualRevokeToken:
    'Le jeton pour {host} a été retiré localement. Révoquez ce jeton personnel sur {host} s’il n’est plus utile.',
  removedManualRevokeProvider:
    'Le compte pour {host} a été retiré localement car son fournisseur n’est plus configuré. Révoquez le jeton directement sur {host}.',
  removedForced:
    'Le compte pour {host} a été retiré localement, mais la révocation en amont a échoué. Révoquez le jeton directement sur {host}.',
  removeTitle: 'Retirer le compte pour {host} ?',
  removeBody:
    'Les espaces de travail cessent aussitôt de l’utiliser. Les fournisseurs pris en charge révoquent aussi le jeton en amont.',
  forceRemoveTitle: 'Impossible de révoquer le jeton sur {host}. Retirer localement quand même ?',
  forceRemoveBody:
    'La révocation en amont a échoué : le jeton peut rester actif sur l’hôte Git tant que vous ne l’y révoquez pas manuellement.',
  forceRemoveAction: 'Retirer localement quand même',
  repositories: 'Dépôts',
  repositoriesHint:
    'Clonés dans le répertoire personnel ou un volume monté au démarrage, en plus de ceux du modèle.',
  find: 'Chercher un dépôt',
  noneFound: 'Aucun dépôt ne correspond.',
  url: 'URL du dépôt',
  ref: 'Branche ou étiquette',
  dir: 'Répertoire',
  modeLabel: 'Mode d’identifiants',
  modes: {
    rw: 'Lecture et écriture',
    ro: 'Lecture seule (sans push)',
    clone_only: 'Clonage seul (aucun identifiant à l’exécution)',
  },
  shallow: 'Clonage superficiel (--depth 1)',
  githubRoNotice:
    'GitHub OAuth classique n’offre pas de portée privée en lecture seule : Lecture seule bloque le push localement, tandis que Clonage seul supprime les identifiants dès la fin du clonage.',
  mountPoint: 'Point de montage',
  homeMount: 'Accueil (~)',
  customPath: 'Chemin personnalisé',
  customPathPlaceholder: '/mnt/data/repo',
  addByURL: 'Ajouter par URL',
  addRepository: 'Ajouter un dépôt',
  accountLabel: 'Compte Git',
  manageAccounts: 'Gérer les comptes Git',
  alreadyAdded: 'Ajouté',
  selectedToFill: 'Sélectionné',
  useInForm: 'Choisir',
  repositoryLimit: 'Un espace de travail peut contenir au plus {max} dépôts.',
  removeRepositoryTitle: 'Retirer {repo} ?',
  cloneFailureDetails: 'Détails de l’échec du clonage',
  viewTasks: 'Ouvrir les tâches de l’espace',
  noRepositories: 'Aucun dépôt ajouté.',
  repositoryAdded: 'Dépôt ajouté.',
  repositoryUpdated: 'Dépôt mis à jour.',
  repositoryRemoved: 'Dépôt retiré. Les fichiers sur le disque sont conservés.',
  clonedOnce: 'Cloné au premier démarrage ; ce qui a changé depuis est conservé.',
  liveCloneHint:
    'Les nouveaux dépôts sont clonés dans un espace en marche sans le redémarrer ; les répertoires existants sont conservés.',
  removeKeepsFiles:
    'Retirer un dépôt arrête seulement sa synchronisation et conserve tous les fichiers sur le disque.',
  hostsTitle: 'Hébergeur Git',
  kind: 'Type',
  kinds: { github: 'GitHub', gitlab: 'GitLab', gitea: 'Gitea' },
  clientID: 'ID client',
  clientSecret: 'Secret client',
  secretKeepHint:
    'Un secret est enregistré. Laissez-le tel quel pour le conserver, ou saisissez une nouvelle valeur pour le remplacer.',
  address: 'Adresse',
  addressHint: 'Où l’hébergeur est servi, p. ex. https://github.com ou https://gitlab.example.org.',
  shownAs: 'Affiché comme',
  name: 'Identifiant',
  nameHint:
    'Minuscules, chiffres et tirets ; il ne change plus ensuite. Tiré de l’adresse s’il est vide.',
  nameRequired: 'Indiquez un identifiant pour cet hébergeur Git.',
  nameDuplicate: 'Un autre hébergeur Git utilise déjà cet identifiant.',
  addHost: 'Ajouter un hébergeur Git',
  editHost: 'Modifier l’hébergeur Git',
  hostsSaved: 'Hébergeurs Git enregistrés.',
  securitySaved: 'Paramètre de sécurité Git enregistré.',
  removeHostTitle: 'Retirer {title} ?',
  removeHostBody:
    'On ne peut plus s’y connecter, et les comptes connectés par lui ne sont plus renouvelés.',
  noHosts: 'Aucun hébergeur Git',
  noHostsBody:
    'Enregistrez une application OAuth sur GitHub, GitLab ou Gitea, puis ajoutez-la ici pour que chacun connecte son compte en un clic.',
  callbackTitle: 'URL de rappel',
  callbackHint: 'Enregistrez chaque application OAuth avec cette URL de rappel.',
  externalUnset:
    'L’URL publique n’est pas réglée dans les paramètres de la plateforme : l’adresse ci-dessus est celle où vous voyez cette page.',
  configureExternalURL: 'Configurer l’URL publique',
  register: {
    github:
      'Sur GitHub : Settings → Developer settings → OAuth Apps. Les portées repo, read:user et user:email sont demandées.',
    gitlab:
      'Sur GitLab : paramètres de l’utilisateur ou du groupe → Applications, avec read_user, read_api, read_repository et write_repository.',
    gitea:
      'Sur Gitea : paramètres utilisateur → Applications → applications OAuth2, en client confidentiel. Les portées write:repository et read:user sont demandées.',
  },
  viaHosts: 'Se connecter par un hébergeur',
  noOAuthHosts:
    'Aucun hébergeur Git OAuth n’est encore configuré. Vous pouvez ajouter des jetons personnels ci-dessous.',
  configureHosts: 'Configurer les hébergeurs Git',
  connectedAs: 'Connecté en tant que {login} · {date}',
  notConnected: 'Non connecté',
  disconnect: 'Déconnecter',
  tokens: 'Jetons',
  tokensHint: 'Pour tout autre hébergeur Git, git se connecte avec un jeton d’accès personnel.',
  tokensHintNoHosts: 'Connectez-vous à n’importe quel hébergeur Git avec un jeton personnel.',
  noTokens: 'Aucun jeton ajouté.',
  connectToPick: 'Connectez un compte dans votre profil pour choisir les dépôts dans une liste.',
  addTokenToClone:
    'Pour les dépôts privés, ajoutez un jeton d’accès personnel dans vos comptes Git.',
  cloning: 'Clonage',
  cloned: 'Cloné',
  cloneFailed: 'Échec du clonage',
  errors: {
    connection_expired: 'La connexion a expiré. Recommencez.',
    provider_failed: 'L’hôte Git n’a pas répondu comme prévu. Réessayez plus tard.',
    not_listable: 'Seuls les comptes connectés via un fournisseur listent leurs dépôts.',
    git_url_userinfo:
      "Les URL Git ne doivent pas contenir d’identifiants intégrés (user:password{'@'}).",
    git_insecure_url:
      'Les URL Git en http:// en clair sont désactivées. Utilisez https:// ou demandez à un administrateur d’activer HTTP non sécurisé.',
    git_revoke_failed:
      'Impossible de révoquer le jeton sur l’hôte Git distant. Réessayez ou confirmez une déconnexion locale forcée.',
  },
  audit: {
    connect: 'Compte Git connecté',
    disconnect: 'Compte Git déconnecté',
    repositories_update: 'Dépôts Git d’un espace mis à jour',
  },
  settings: {
    sections: {
      git: 'Git',
    },
    fields: {
      git: {
        providers: 'Hébergeurs Git',
        allow_insecure_http: 'Autoriser les URL HTTP non sécurisées',
        Provider: {
          name: 'Nom',
          kind: 'Type',
          title: 'Nom affiché',
          base_url: 'Adresse',
          client_id: 'ID client',
          client_secret: 'Secret client',
        },
      },
    },
    hints: {
      git: {
        providers:
          'On y connecte son compte. Enregistrez chacun avec {console}/v1/git/callback comme URL de rappel.',
        allow_insecure_http:
          'Autorise les hôtes et URL de dépôts Git en http:// en clair. Laisser désactivé hors des environnements de développement isolés.',
        Provider: {
          title: 'Le nom si vide.',
          base_url: 'p. ex. https://github.com ou https://gitlab.example.org.',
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
