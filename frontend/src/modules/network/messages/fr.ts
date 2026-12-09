export default {
  title: 'Réseau',
  description:
    'Empêche les espaces de travail de se joindre entre eux et applique les règles des administrateurs et des espaces lorsque l’isolation réseau est active.',
  nav: { network: 'Réseau' },
  order:
    'Les règles de la plateforme s’appliquent d’abord à tous les nœuds de travail. Elles sont évaluées dans l’ordre et la première règle correspondante décide. La connectivité essentielle de la plateforme et le DNS restent toujours autorisés.',
  then: 'Viennent ensuite les règles du nœud de travail de l’espace, puis celles de l’espace lui-même (pour autoriser les espaces de son équipe). Trafic sans règle : les autres espaces ne peuvent pas le joindre, et il peut joindre l’extérieur.',
  none: 'Aucune règle : les espaces sont isolés entre eux et peuvent joindre l’extérieur.',
  add: 'Ajouter une règle',
  saved: 'Règles enregistrées. Les espaces en cours les appliquent dans la minute.',
  ruleSaved: 'Règle réseau de l’espace enregistrée.',
  ruleRemoved: 'Règle réseau de l’espace retirée.',
  loadFailed: 'Les règles ne peuvent pas être chargées',
  up: 'Monter',
  down: 'Descendre',
  platform: 'Plateforme',
  scopes: 'Règles de',
  workerOrder:
    'Ces règles s’appliquent aux espaces de ce nœud de travail, après celles de la plateforme et avant celles des espaces.',
  enforcement: 'Politiques réseau :',
  by: { platform: 'plateforme', worker: 'nœud' },
  unenforced:
    'L’isolation réseau n’est pas appliquée dans cet environnement : ces règles restent sans effet tant qu’elle ne l’est pas.',
  unchecked:
    'L’application de l’isolation réseau dans cet environnement n’est pas encore confirmée.',
  rule: 'Règle',
  keep: 'Garder',
  direction: 'Sens',
  ingress: 'Vers l’espace',
  egress: 'Depuis l’espace',
  actionLabel: 'Action',
  action: { allow: 'Autoriser', deny: 'Refuser' },
  peer: 'Pair',
  peerCidrHint: 'Une adresse IPv4 ou IPv6 ou un bloc CIDR, p. ex. 10.0.0.0/8 ou fd00::/8.',
  peerInvalid: 'Saisissez une adresse IPv4/IPv6 ou un bloc CIDR valide (p. ex. 10.0.0.0/8).',
  peerHostBits:
    'Le bloc CIDR contient des bits d’hôte au-delà du préfixe (p. ex. utilisez 10.0.0.0/8 plutôt que 10.0.0.1/8).',
  from: { team: 'Espaces de son équipe', workspaces: 'Tous les espaces' },
  reachedFrom: { team: 'Depuis les espaces de son équipe', workspaces: 'Depuis tous les espaces' },
  to: 'Vers {peer}',
  protocol: 'Protocole',
  anyProtocol: 'Tous',
  ports: 'Ports',
  portsHint:
    'Un port unique (p. ex. 22) ou une plage (p. ex. 8000-8100) ; vide signifie tous les ports.',
  portsInvalid: 'Saisissez un port (1–65535) ou une plage comme 8000-8100 (sans virgules).',
  everyPort: 'Tous les ports',
  note: 'Note',
  all: 'tout le trafic',
  anyOn: 'port {ports}',
  reachedBy: 'Le trafic entrant suit ces règles :',
  isolated: 'Aucun autre espace ne peut le joindre.',
  remove: 'Retirer',
  wholeTeam: 'Toute l’équipe',
  allow: 'Autoriser',
  reaching: 'Il joint tout, sauf ce que disent ces règles :',
  audit: {
    update: 'Règles réseau de la plateforme modifiées',
    worker: 'Règles réseau d’un nœud de travail modifiées',
  },
  isolation: 'Isoler les espaces',
  isolationHint:
    'Activé, les espaces sont isolés entre eux et joignent l’extérieur, sauf règles contraires. Désactivé, le trafic est libre et aucune règle ne s’applique.',
  isolationOffTitle: 'Désactiver l’isolation des espaces ?',
  isolationOffBody:
    'Les espaces de tous les nœuds pourront se joindre entre eux et les règles réseau ne s’appliqueront plus.',
  isolationOffAction: 'Désactiver l’isolation',
  isolationOnTitle: 'Activer l’isolation des espaces ?',
  isolationOnBody:
    'Les espaces seront isolés entre eux et régis par les règles réseau de la plateforme, des nœuds et des espaces.',
  isolationOnAction: 'Activer l’isolation',
  notIsolated: 'La plateforme n’isole pas les espaces : son trafic est libre.',
  isolationOff:
    'Les espaces ne sont pas isolés : aucune règle ci-dessous ne s’applique tant qu’ils ne le sont pas.',
  unenforcedWorkers:
    'Ces nœuds de travail n’appliquent pas les politiques réseau, rien n’isole donc leurs espaces : {names}',
  settings: {
    sections: {
      network: 'Réseau',
    },
    fields: {
      network: {
        isolation: 'Isoler les espaces',
        rules: 'Règles de la plateforme',
      },
    },
  },
}
