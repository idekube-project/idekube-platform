export default {
  title: 'Git',
  description:
    'Clone des dépôts dans les espaces de travail et laisse git utiliser les comptes de chacun sur GitHub, GitLab, Gitea et d’autres hôtes.',
  tabs: { git: 'Git' },
  accounts: 'Comptes Git',
  accountsHint: 'git s’en sert pour récupérer et pousser depuis vos espaces de travail.',
  connect: 'Connecter {provider}',
  addToken: 'Ajouter un jeton',
  add: 'Ajouter',
  none: 'Aucun compte connecté pour l’instant.',
  through: 'Connecté via {provider}',
  token: 'Jeton',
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
    'Clonés dans le répertoire personnel au premier démarrage, en plus de ceux du modèle.',
  find: 'Chercher un dépôt',
  noneFound: 'Aucun dépôt ne correspond.',
  url: 'URL du dépôt',
  ref: 'Branche ou étiquette',
  dir: 'Répertoire',
  addByURL: 'Ajouter par URL',
  clonedOnce: 'Cloné au premier démarrage ; ce qui a changé depuis est conservé.',
  errors: {
    connection_expired: 'La connexion a expiré. Recommencez.',
    provider_failed: 'L’hôte Git n’a pas répondu comme prévu. Réessayez plus tard.',
    not_listable: 'Seuls les comptes connectés via un fournisseur listent leurs dépôts.',
  },
  audit: { connect: 'Compte Git connecté', disconnect: 'Compte Git déconnecté' },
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
          'On y connecte son compte ; enregistrez chacun avec <external_url>/v1/git/callback comme rappel.',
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
