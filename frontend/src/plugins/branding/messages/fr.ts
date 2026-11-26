export default {
  title: 'Image de marque',
  description:
    'Habille la plateforme des couleurs, du logo, de l’icône et du fond de connexion de l’établissement.',
  nav: { branding: 'Image de marque' },
  identity: 'Nom et couleurs',
  identityHint: 'Le nom de la plateforme et la couleur de ses boutons, liens et accents.',
  siteName: 'Nom',
  primary: 'Couleur',
  primaryHint: 'Dans le thème clair.',
  primary_dark: 'Couleur dans le sombre',
  primary_darkHint: 'Vide éclaircit la couleur du thème clair.',
  platformColour: 'Celle de la plateforme',
  reset: 'Revenir à celle de la plateforme',
  light: 'Clair',
  dark: 'Sombre',
  saved: 'Enregistré.',
  images: 'Images',
  imagesHint:
    'PNG, JPEG, GIF, WebP, SVG ou ICO. Les navigateurs les gardent jusqu’à ce qu’elles changent.',
  image: {
    logo: 'Logo',
    favicon: 'Icône',
    login_background: 'Fond de connexion',
    background: 'Fond de l’application',
  },
  imageHint: {
    logo: 'Carré, dans la barre latérale et sur la page de connexion ; SVG vectoriel ou image jusqu’à 512 Kio.',
    favicon:
      'L’icône de l’onglet du navigateur ; suit le logo et la couleur du thème par défaut. SVG vectoriel, ICO ou image jusqu’à 256 Kio.',
    login_background:
      'Derrière la page de connexion, qu’il couvre ; les grandes images sont recadrées et compressées sous 4 Mio.',
    background:
      'Derrière chaque page une fois connecté, voilé de la couleur du thème ; les grandes images sont recadrées et compressées sous 4 Mio.',
  },
  faviconFollowsLogo:
    'Suit automatiquement le logo (redimensionné pour l’onglet). Téléversez une image pour le remplacer.',
  faviconFollowsTheme:
    'Suit automatiquement le logo par défaut et la couleur du thème actif. Téléversez une image pour le remplacer.',
  default: 'Par défaut',
  upload: 'Téléverser',
  uploaded: 'Image enregistrée.',
  fileTooLarge: 'Cette image dépasse la limite navigateur de {max}.',
  crop: 'Recadrer',
  cropLogoTitle: 'Ajuster le logo',
  cropLogoHint:
    'Faites glisser pour recadrer et zoomez pour ajuster au cadre carré. Enregistré en 512×512, ou téléversez un SVG directement.',
  cropFaviconTitle: 'Ajuster l’icône',
  cropFaviconHint:
    'Faites glisser pour recadrer et zoomez pour l’icône d’onglet. Enregistré sous 256 Kio, ou téléversez un SVG/ICO directement.',
  cropBackdropTitle: 'Ajuster : {name}',
  cropBackdropHint: 'Choisissez un format, déplacez et zoomez. Exporté automatiquement sous 4 Mio.',
  resetImage: 'Réinitialiser',
  resetImageTitle: 'Réinitialiser {name} ?',
  resetImageBody:
    'L’image téléversée sera supprimée et l’apparence par défaut de la plateforme sera utilisée.',
  siteNameReset: 'Le nom du site a été réinitialisé.',
  remove: 'Retirer l’image',
  removed: 'Image retirée.',
  cdn: 'Distribution CDN',
  cdnHint:
    'Distribuez les images de marque via un CDN avec mise en cache immuable par empreinte et en-têtes CORS.',
  cdnUrl: 'URL d’origine CDN',
  cdnUrlHint:
    'URL de base http:// ou https:// facultative (ex. https://cdn.example.com). Vide sert depuis l’origine de la plateforme.',
  cdnReset: 'L’URL CDN a été réinitialisée.',
  audit: {
    image_set: 'A défini une image de marque',
    image_delete: 'A retiré une image de marque',
  },
  settings: {
    sections: { branding: 'Image de marque' },
    fields: {
      branding: {
        primary: 'Couleur',
        primary_dark: 'Couleur dans le sombre',
        cdn_url: 'URL d’origine CDN',
      },
    },
    hints: {
      branding: {
        cdn_url:
          'URL CDN facultative pour les images de marque (ex. https://cdn.example.com) ; vide sert depuis la plateforme.',
      },
    },
  },
}
