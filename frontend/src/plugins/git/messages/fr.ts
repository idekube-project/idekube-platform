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
  username: 'Nom d’utilisateur',
  tokenLabel: 'Jeton',
  tokenHint: 'Un jeton d’accès personnel autorisé à lire et écrire les dépôts.',
  tokenAdded: 'Jeton ajouté.',
  connected: 'Votre compte {provider} est connecté.',
  removed: 'Le compte pour {host} est retiré.',
  removeTitle: 'Retirer le compte pour {host} ?',
  removeBody: 'Les espaces de travail cessent aussitôt de l’utiliser.',
  repositories: 'Dépôts',
  repositoriesHint:
    'Clonés dans le répertoire personnel ou un volume monté au démarrage, en plus de ceux du modèle.',
  find: 'Chercher un dépôt',
  noneFound: 'Aucun dépôt ne correspond.',
  url: 'URL du dépôt',
  ref: 'Branche ou étiquette',
  dir: 'Répertoire',
  mountPoint: 'Point de montage',
  homeMount: 'Accueil (~)',
  customPath: 'Chemin personnalisé',
  customPathPlaceholder: '/mnt/data/repo',
  addByURL: 'Ajouter par URL',
  addRepository: 'Ajouter un dépôt',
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
  address: 'Adresse',
  addressHint: 'Où l’hébergeur est servi, p. ex. https://github.com ou https://gitlab.example.org.',
  shownAs: 'Affiché comme',
  name: 'Identifiant',
  nameHint:
    'Minuscules, chiffres et tirets ; il ne change plus ensuite. Tiré de l’adresse s’il est vide.',
  addHost: 'Ajouter un hébergeur Git',
  editHost: 'Modifier l’hébergeur Git',
  hostsSaved: 'Hébergeurs Git enregistrés.',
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
  register: {
    github:
      'Sur GitHub : Settings → Developer settings → OAuth Apps. Les portées repo, read:user et user:email sont demandées.',
    gitlab:
      'Sur GitLab : paramètres de l’utilisateur ou du groupe → Applications, avec read_user, read_api, read_repository et write_repository.',
    gitea:
      'Sur Gitea : paramètres utilisateur → Applications → applications OAuth2, en client confidentiel. Les portées write:repository et read:user sont demandées.',
  },
  viaHosts: 'Se connecter par un hébergeur',
  connectedAs: 'Connecté en tant que {login} · {date}',
  notConnected: 'Non connecté',
  disconnect: 'Déconnecter',
  tokens: 'Jetons',
  tokensHint: 'Pour tout autre hébergeur Git, git se connecte avec un jeton d’accès personnel.',
  noTokens: 'Aucun jeton ajouté.',
  connectToPick: 'Connectez un compte dans votre profil pour choisir les dépôts dans une liste.',
  cloning: 'Clonage',
  cloned: 'Cloné',
  cloneFailed: 'Échec du clonage',
  errors: {
    connection_expired: 'La connexion a expiré. Recommencez.',
    provider_failed: 'L’hôte Git n’a pas répondu comme prévu. Réessayez plus tard.',
    not_listable: 'Seuls les comptes connectés via un fournisseur listent leurs dépôts.',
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
