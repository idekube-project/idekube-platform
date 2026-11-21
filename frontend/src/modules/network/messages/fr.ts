export default {
  title: 'Réseau',
  description:
    'Empêche les espaces de travail de se joindre entre eux, et applique les autres règles des administrateurs et des espaces, là où le cluster applique NetworkPolicy.',
  nav: { network: 'Réseau' },
  order:
    'Les règles de la plateforme viennent en premier, pour chaque worker. Elles sont lues dans l’ordre, et la première qui porte sur un trafic décide. Les espaces sont toujours joints par leur worker, et joignent celui-ci et le DNS.',
  then: 'Après les règles de la plateforme viennent celles du worker de l’espace, puis celles propres à chaque espace, qui laissent entrer des espaces de son équipe. Pour ce qu’aucune règle ne décide : rien d’autre ne joint un espace, et il joint tout le reste.',
  none: 'Aucune règle : les espaces ne sont joints que par leur worker, et joignent tout.',
  add: 'Ajouter une règle',
  saved: 'Règles enregistrées. Les espaces en cours les appliquent dans la minute.',
  loadFailed: 'Les règles ne peuvent pas être chargées',
  up: 'Monter',
  down: 'Descendre',
  platform: 'Plateforme',
  scopes: 'Règles de',
  workerOrder:
    'Ces règles s’appliquent aux espaces de ce worker, après celles de la plateforme et avant celles des espaces.',
  enforcement: 'Politiques réseau :',
  by: { platform: 'plateforme', worker: 'worker' },
  unenforced:
    'Le réseau de ce worker n’applique pas les politiques réseau : ces règles ne changent rien tant qu’il ne le fait pas.',
  unchecked: 'On ne sait pas encore si ce worker applique les politiques réseau.',
  rule: 'Règle',
  keep: 'Garder',
  direction: 'Sens',
  ingress: 'Vers l’espace',
  egress: 'Depuis l’espace',
  actionLabel: 'Action',
  action: { allow: 'Autoriser', deny: 'Refuser' },
  peer: 'Pair',
  from: { team: 'Espaces de son équipe', workspaces: 'Tous les espaces' },
  reachedFrom: { team: 'Depuis les espaces de son équipe', workspaces: 'Depuis tous les espaces' },
  to: 'Vers {peer}',
  protocol: 'Protocole',
  anyProtocol: 'Tous',
  ports: 'Ports',
  portsHint: 'Un port ou une plage ; vide signifie tous les ports.',
  everyPort: 'Tous les ports',
  note: 'Note',
  all: 'tout le trafic',
  anyOn: 'port {ports}',
  reachedBy: 'Joint par son worker, et comme suit :',
  isolated: 'Rien d’autre ne le joint.',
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
    'Les espaces ne sont joints que par leur worker et joignent tout, sauf ce que disent les règles. Désactivé, leur trafic est libre et aucune règle ne s’applique.',
  notIsolated: 'La plateforme n’isole pas les espaces : son trafic est libre.',
  isolationOff:
    'Les espaces ne sont pas isolés : aucune règle ci-dessous ne s’applique tant qu’ils ne le sont pas.',
  unenforcedWorkers:
    'Ces workers n’appliquent pas les politiques réseau, rien n’isole donc leurs espaces : {names}',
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
