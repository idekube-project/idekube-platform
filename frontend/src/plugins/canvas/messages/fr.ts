export default {
  title: 'Canvas',
  description:
    'Permet aux enseignants de placer des activités avec leurs fichiers de cours dans Canvas, et toute plateforme LTI 1.3, d’où les étudiants arrivent dans un espace de travail.',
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
    'Une clé développeur de l’API REST de la plateforme, dont l’URI de redirection est <plateforme>/v1/canvas/oauth/callback : les enseignants choisissent les fichiers avec elle.',
  apiClientSecret: 'Son secret',
  autoCreate: 'Créer un compte à la première connexion',
  learnerQuota: 'Quota par étudiant',
  learnerQuotaHint:
    'L’équipe d’un cours dispose d’autant par étudiant ; vide garde le quota propre des équipes.',
  saved: 'Enregistré.',
  removed: '{title} est retirée.',
  removeTitle: 'Retirer {title} ?',
  removeBody:
    'Les équipes de ses cours restent ; leurs liens dans la plateforme cessent de fonctionner.',
  placeTitle: 'Placer une activité IDEKube',
  placeHint:
    'Les étudiants de {course} qui l’ouvrent démarrent un espace de travail avec ce que vous choisissez ici.',
  activityTitle: 'Titre',
  allow: 'Autoriser l’accès aux fichiers du cours',
  allowHint: 'Pour donner des fichiers à l’activité, autorisez IDEKube à les lire en votre nom.',
  filesUnset: 'Aucun administrateur n’a donné à IDEKube de clé développeur pour les fichiers.',
  noFiles: 'Le cours n’a aucun fichier.',
  chosenFiles: '{n} fichiers choisis, {size}',
  place: 'Ajouter au cours',
  placeFailed: 'L’activité ne peut pas être placée',
  openFailed: 'L’activité ne peut pas être ouverte',
  taking: 'Récupération depuis le cours…',
  takingFailed: 'La récupération a échoué',
  filesTaken: '{n} fichiers',
  start: 'Démarrer mon espace de travail',
  openWorkspace: 'Ouvrir l’espace de travail',
  sync: 'Récupérer à nouveau les fichiers',
  syncing: 'Les fichiers sont récupérés à nouveau ; les espaces qui les ont gardent les leurs.',
  filesWhere:
    'Les fichiers sont placés dans votre répertoire personnel, sous le nom du cours et de l’activité, au premier démarrage.',
  errors: {
    course_activity_only:
      'Dans un cours, les étudiants démarrent leurs espaces depuis ses activités.',
    lms_unauthorized: 'Autorisez à nouveau IDEKube à lire vos fichiers sur la plateforme.',
    lms_api_unset: 'IDEKube n’a pas de clé développeur pour les fichiers de la plateforme.',
    lms_failed: 'La plateforme n’a pas répondu comme prévu. Réessayez plus tard.',
    activity_workspace_exists: 'Vous avez déjà un espace de travail pour cette activité.',
    activity_template_gone:
      'Le modèle de l’activité a été supprimé. Demandez à l’enseignant de la replacer.',
    lms_course_unknown:
      'La plateforme n’a pas dit de quel cours il s’agit. Relancez IDEKube depuis le cours.',
    lti_message: 'IDEKube ne prend pas en charge ce type de lancement.',
    lti_no_account: 'Aucun compte ne vous est associé. Demandez à un administrateur d’IDEKube.',
    lti_refused: 'La plateforme a refusé le lancement : {message}',
    lti_state:
      'Votre navigateur n’a pas gardé le lancement. Autorisez les cookies pour IDEKube, ou ouvrez l’activité dans un nouvel onglet.',
    lti_token: 'Le jeton de la plateforme n’est pas valide. Relancez l’activité.',
  },
  audit: {
    register: 'Inscription auprès d’un LMS',
    update: 'Inscription à un LMS modifiée',
    unregister: 'Désinscription d’un LMS',
    course: 'Équipe de cours créée',
    place: 'Activité placée',
  },
  settings: {
    sections: {
      canvas: 'Canvas',
    },
    fields: {
      canvas: {
        max_files_mb: 'Fichiers de cours d’une activité au plus',
      },
    },
  },
}
