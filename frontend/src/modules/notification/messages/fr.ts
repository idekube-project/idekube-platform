export default {
  title: 'Notifications',
  description:
    'Informe chacun de ce qui le concerne, dans une boîte de réception et par e-mail, et permet aux administrateurs de faire des annonces.',
  nav: { notifications: 'Notifications', announcements: 'Annonces' },
  tabs: { notifications: 'Notifications' },
  inbox: 'Notifications',
  unread: '{n} notification non lue | {n} notifications non lues',
  readAll: 'Tout marquer comme lu',
  seeAll: 'Voir toutes les notifications',
  empty: 'Rien de nouveau.',
  message: 'Message',
  when: 'Quand',
  show: 'Afficher',
  all: 'Toutes',
  unreadOnly: 'Non lues',
  form: { title: 'Titre', body: 'Message' },
  audience: 'Destinataires',
  audiences: {
    all: 'Tout le monde',
    teams: "Membres d'équipes",
    roles: 'Détenteurs de rôles',
    users: 'Personnes',
    teamsCount: '{n} équipe | {n} équipes',
    rolesCount: '{n} rôle | {n} rôles',
    usersCount: '{n} personne | {n} personnes',
  },
  find: 'Chercher par nom',
  chosen: 'Aucun choisi | {n} choisi | {n} choisis',
  alsoEmail: 'Envoyer aussi par e-mail',
  recipients: 'Destinataires',
  byEmail: 'E-mail',
  announce: 'Nouvelle annonce',
  send: 'Envoyer',
  announced: "L'annonce est en route.",
  noAnnouncements: "Pas encore d'annonce.",
  test: "Envoyer un e-mail d'essai",
  testQueued: "Un e-mail d'essai vous est envoyé.",
  testNotQueued:
    'Aucun e-mail ne peut partir : configurez un serveur de messagerie, et une adresse e-mail sur votre profil.',
  byEmailTitle: 'E-mail',
  byEmailHint: 'Tout arrive dans votre boîte ici. Choisissez ce qui est aussi envoyé à {email}.',
  noEmail: 'Ajoutez une adresse e-mail à votre compte pour recevoir des notifications par e-mail.',
  noMailServer:
    'La plateforme n’envoie pas d’e-mails : les notifications n’arrivent que dans votre boîte ici.',
  saved: 'Préférences enregistrées.',
  kinds: {
    announcement: { label: 'Annonces' },
    test: { label: 'Essai' },
    workspace: {
      idle: {
        label: 'Un espace de travail arrêté faute d’utilisation',
        title: 'Votre espace de travail {name} a été arrêté',
        body: "Votre espace de travail {name} a été arrêté faute d'utilisation. Redémarrez-le quand vous en avez besoin.",
      },
      credit: {
        label: 'Un espace de travail arrêté faute de crédit',
        title: 'Votre espace de travail {name} a été arrêté : plus de crédit',
        body: "Votre espace de travail {name} a été arrêté car son équipe n'a plus de crédit. Demandez-en aux administrateurs de l'équipe.",
      },
      failed: {
        label: "Un espace de travail n'a pas démarré",
        title: "Votre espace de travail {name} n'a pas démarré",
        body: "Votre espace de travail {name} n'a pas démarré : {message}",
      },
    },
    template: {
      approved: {
        label: 'Un de vos modèles a été approuvé',
        title: 'Votre modèle {name} a été approuvé',
        body: 'La révision {revision} de votre modèle {name} a été approuvée et publiée.',
      },
      rejected: {
        label: 'Un de vos modèles a été refusé',
        title: 'Votre modèle {name} a été refusé',
        body: 'La révision {revision} de votre modèle {name} a été refusée : {note}',
      },
    },
  },
  audit: { announce: 'Annonce publiée' },
  settings: {
    sections: {
      notification: 'Notifications',
    },
    fields: {
      notification: {
        smtp_host: 'Serveur de courriel',
        smtp_port: 'Port',
        smtp_security: 'Sécurité de la connexion',
        smtp_username: 'Utilisateur',
        smtp_password: 'Mot de passe',
        from: 'Expéditeur',
        emails_per_minute: 'Courriels par minute au plus',
        retention_days: 'Conserver les notifications',
      },
    },
    hints: {
      notification: {
        smtp_host: 'Vide n’envoie aucun courriel.',
        smtp_username: 'Vide envoie sans se connecter.',
        from: "p. ex. IDEKube <noreply{'@'}example.org>.",
        emails_per_minute: 'Toutes répliques confondues.',
        retention_days: 'Lues ou non.',
      },
    },
    options: {
      notification: {
        smtp_security: {
          starttls: 'STARTTLS',
          tls: 'TLS',
          none: 'Aucune',
        },
      },
    },
  },
}
