export default {
  title: 'Canvas',
  description:
    'Permet aux enseignants de placer des activités avec leurs fichiers de cours dans Canvas, et toute plateforme LTI 1.3, d’où les étudiants arrivent dans un espace de travail.',
  tabs: { canvas: 'Canvas' },
  nav: { canvas: 'Canvas' },
  platform: 'Plateforme',
  files: 'Fichiers du cours',
  filesOn: 'Choisis par les enseignants',
  filesOff: 'Pas de clé développeur',
  registered: 'Inscrite le',
  register: 'Inscrire auprès d’une plateforme',
  registerHint:
    'Dans Canvas, un administrateur ouvre Admin → Clés développeur → + Clé développeur → Inscription LTI, colle ce lien et active la nouvelle clé. Le lien sert une fois, dans l’heure.',
  byHand: 'Une plateforme sans inscription dynamique prend plutôt ces adresses :',
  loginURL: 'URL de connexion',
  launchURL: 'URL de lancement',
  jwksURL: 'Clés publiques',
  none: 'Aucune plateforme inscrite',
  noneBody: 'Inscrivez la plateforme auprès de Canvas ou d’une autre plateforme LTI 1.3.',
  edit: 'Réglages de la plateforme',
  apiClientID: 'Clé développeur des fichiers (client id)',
  apiHint:
    'Une clé développeur de l’API REST de la plateforme, dont l’URI de redirection est {console}/v1/canvas/oauth/callback : les enseignants choisissent les fichiers avec elle.',
  apiClientSecret: 'Son secret',
  secretKeepHint:
    'Un secret est enregistré. Laissez-le tel quel pour le conserver, ou saisissez une nouvelle valeur pour le remplacer.',
  callbackTitle: 'URL de rappel OAuth',
  callbackHint:
    'Utilisez cette URI de redirection lors de la création de la clé développeur API REST dans la plateforme afin que les enseignants puissent choisir les fichiers du cours.',
  externalUnset: 'L’URL publique n’est pas configurée ; cette adresse est utilisée par défaut.',
  configureExternalURL: 'Configurer l’URL publique',
  saved: 'Enregistré.',
  removed: '{title} est retirée.',
  removeTitle: 'Retirer {title} ?',
  removeBody:
    'Les équipes liées et les espaces de travail restent ; les liens de cette plateforme cessent de fonctionner.',
  connectTitle: 'Connecter votre compte {platform}',
  connectedTitle: 'Connecté',
  connectWho: '{person} ({email}) a ouvert IDEKube depuis {course}.',
  connectBody:
    'Le connecter à votre compte IDEKube {username} ? Ses lancements depuis le LMS vous mèneront alors au cours ici. Une connexion n’ouvre de session pour personne ; vous pouvez la retirer depuis votre profil.',
  connectedElsewhere:
    'Il est connecté à un autre compte IDEKube que {username}. Connectez-vous avec ce compte, ou déconnectez-le depuis son profil.',
  connectedPlacing: 'Revenez à {platform} pour placer l’activité.',
  connect: 'Connecter et continuer',
  connectedNow: 'Connecté.',
  switchAccount: 'Se connecter avec un autre compte',
  pickerConnect:
    'Pour placer des activités, {person} connecte d’abord un compte IDEKube, dans une fenêtre où vous vous connectez à IDEKube.',
  connectAccount: 'Connecter un compte IDEKube',
  connections: 'Connexions aux LMS',
  connectionsHint:
    'Qui vous êtes sur un LMS, connecté à ce compte : ses lancements vous mènent à vos cours ici. Ils n’ouvrent jamais de session.',
  noConnections:
    'Rien n’est connecté. Vous connectez la première fois que vous ouvrez IDEKube depuis un LMS.',
  connectedOn: 'connecté le {date}',
  disconnect: 'Déconnecter',
  disconnected: 'Déconnecté.',
  disconnectTitle: 'Déconnecter {person} de {platform} ?',
  disconnectBody:
    'Vous restez dans les équipes rejointes, et IDEKube ne lit plus vos fichiers de cours là-bas. Le prochain lancement demandera de vous connecter à nouveau.',
  placeTitle: 'Placer une activité IDEKube',
  placeHint:
    'Les étudiants de {course} qui l’ouvrent démarrent un espace de travail avec ce que vous choisissez ici.',
  activityTitle: 'Titre',
  courseTeam: 'Équipe du cours',
  courseTeamHint:
    'Facultatif. Les étudiants qui rejoignent cette équipe partagée utilisent son quota ; sans équipe liée, chacun utilise ses propres équipes.',
  noCourseTeam: 'Aucune équipe liée (chacun utilise ses équipes)',
  courseTeamSaved: 'Équipe du cours enregistrée.',
  workspaceTeam: 'Équipe',
  teamCourseJoin: '{name} (équipe du cours · rejoindre)',
  teamCourse: '{name} (équipe du cours)',
  teamPersonal: '{name} (équipe personnelle)',
  workspaceTeamJoinHint:
    'Le démarrage rejoint l’équipe du cours et utilise son quota ; les enseignants peuvent voir l’espace et y aider.',
  workspaceTeamCourseHint:
    'Utilise le quota partagé de l’équipe du cours ; les enseignants peuvent voir l’espace et y aider.',
  workspaceTeamOwnHint: 'Utilise le quota propre de cette équipe sans rejoindre l’équipe du cours.',
  allow: 'Autoriser l’accès aux fichiers du cours',
  reauthorize: 'Réautoriser l’accès',
  allowHint: 'Pour donner des fichiers à l’activité, autorisez IDEKube à les lire en votre nom.',
  popupBlocked: 'Votre navigateur a bloqué la fenêtre contextuelle. Ouvrez-la directement.',
  openWindow: 'Ouvrir la fenêtre',
  noTemplates:
    'Aucun modèle publié n’est disponible. Demandez à un administrateur de publier un modèle avant de placer une activité.',
  filesUnset: 'Aucun administrateur n’a donné à IDEKube de clé développeur pour les fichiers.',
  noFiles: 'Le cours n’a aucun fichier.',
  chosenFiles: '{n} fichiers choisis, {size}',
  place: 'Ajouter au cours',
  placeFailed: 'L’activité ne peut pas être placée',
  openFailed: 'L’activité ne peut pas être ouverte',
  taking: 'Récupération depuis le cours…',
  takingFailed: 'La récupération a échoué',
  filesTaken: '{n} fichiers',
  noTeams:
    'Vous n’avez aucune équipe autorisée à créer un espace pour cette activité. Demandez à votre enseignant de lier une équipe de cours ou à un administrateur de vous donner accès.',
  workspaceFailed: 'Cet espace de travail n’a pas pu démarrer. Consultez ses détails ou réessayez.',
  workspaceDetails: 'Détails de l’espace',
  start: 'Démarrer mon espace de travail',
  openWorkspace: 'Ouvrir l’espace de travail',
  sync: 'Récupérer à nouveau les fichiers',
  syncing: 'Les fichiers sont récupérés à nouveau ; les espaces qui les ont gardent les leurs.',
  filesWhere:
    'Les fichiers sont placés dans votre répertoire personnel, sous le nom du cours et de l’activité, au premier démarrage.',
  errors: {
    canvas_not_connected: 'Connectez d’abord un compte IDEKube.',
    canvas_connected_elsewhere: 'Cette personne du LMS est connectée à un autre compte IDEKube.',
    lms_unauthorized: 'Autorisez à nouveau IDEKube à lire vos fichiers sur la plateforme.',
    lms_api_unset: 'IDEKube n’a pas de clé développeur pour les fichiers de la plateforme.',
    lms_failed: 'La plateforme n’a pas répondu comme prévu. Réessayez plus tard.',
    activity_workspace_exists: 'Vous avez déjà un espace de travail pour cette activité.',
    activity_template_gone:
      'Le modèle de l’activité a été supprimé. Demandez à l’enseignant de la replacer.',
    lms_course_unknown:
      'La plateforme n’a pas dit de quel cours il s’agit. Relancez IDEKube depuis le cours.',
    lti_message: 'IDEKube ne prend pas en charge ce type de lancement.',
    lti_refused: 'La plateforme a refusé le lancement : {message}',
    lti_state:
      'Votre navigateur n’a pas gardé le lancement. Autorisez les cookies pour IDEKube, ou ouvrez l’activité dans un nouvel onglet.',
    lti_token: 'Le lancement depuis la plateforme n’a pas pu être vérifié. Relancez l’activité.',
  },
  audit: {
    connect: 'A connecté une personne d’un LMS',
    disconnect: 'A déconnecté une personne d’un LMS',
    register: 'Inscription auprès d’un LMS',
    update: 'Inscription à un LMS modifiée',
    unregister: 'Désinscription d’un LMS',
    course: 'Équipe liée au cours mise à jour',
    place: 'Activité placée',
  },
  settings: {
    sections: {
      canvas: 'Canvas',
    },
    fields: {
      canvas: {
        max_files_mb: 'Fichiers de cours d’une activité au plus',
        allow_private_networks: 'Autoriser les réseaux privés pour le LMS',
      },
    },
    hints: {
      canvas: {
        allow_private_networks:
          'Autorise les requêtes sortantes vers des adresses privées ou locales (pour les instances Canvas auto-hébergées sur un réseau interne).',
      },
    },
  },
}
