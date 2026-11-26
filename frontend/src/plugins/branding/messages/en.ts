export default {
  title: 'Branding',
  description:
    'Dresses the platform in an installation’s own colours, logo, favicon and sign-in backdrop.',
  nav: { branding: 'Branding' },
  identity: 'Name and colours',
  identityHint: 'How the platform is called and the colour of its buttons, links and highlights.',
  siteName: 'Name',
  primary: 'Colour',
  primaryHint: 'In the light theme.',
  primary_dark: 'Colour in the dark',
  primary_darkHint: 'Empty lightens the colour of the light theme.',
  platformColour: 'The platform’s',
  reset: 'Back to the platform’s',
  light: 'Light',
  dark: 'Dark',
  saved: 'Saved.',
  images: 'Images',
  imagesHint: 'PNG, JPEG, GIF, WebP, SVG or ICO. Browsers keep them until they change.',
  image: {
    logo: 'Logo',
    favicon: 'Favicon',
    login_background: 'Sign-in backdrop',
    background: 'Backdrop',
  },
  imageHint: {
    logo: 'Square, in the sidebar and on the sign-in page; SVG vector or bitmap up to 512 KiB.',
    favicon:
      'The icon of the browser’s tab; follows the logo and theme colour by default. SVG vector, ICO or bitmap up to 256 KiB.',
    login_background:
      'Behind the sign-in page, covering it; large images are cropped and compressed under 4 MiB.',
    background:
      'Behind every page once signed in, veiled in the theme’s colour; large images are cropped and compressed under 4 MiB.',
  },
  faviconFollowsLogo:
    'Following the logo (scaled for the browser tab). Upload an image to override.',
  faviconFollowsTheme:
    'Following the default logo and active theme colour. Upload an image to override.',
  default: 'Default',
  upload: 'Upload',
  uploaded: 'Image saved.',
  fileTooLarge: 'This image exceeds the {max} client limit.',
  crop: 'Adjust',
  cropLogoTitle: 'Adjust logo',
  cropLogoHint:
    'Drag to reposition and zoom to fit the square frame. Saved as a crisp 512×512 image, or upload an SVG directly.',
  cropFaviconTitle: 'Adjust favicon',
  cropFaviconHint:
    'Drag to reposition and zoom to fit the square tab icon. Saved within 256 KiB, or upload SVG/ICO directly.',
  cropBackdropTitle: 'Adjust {name}',
  cropBackdropHint:
    'Choose an aspect ratio, drag to reframe and zoom. Exported automatically within 4 MiB.',
  resetImage: 'Reset',
  resetImageTitle: 'Reset {name}?',
  resetImageBody: 'The uploaded image will be removed and the platform default will be used.',
  siteNameReset: 'Site name reset to default.',
  remove: 'Remove the image',
  removed: 'Image removed.',
  cdn: 'CDN distribution',
  cdnHint:
    'Accelerate branding images from a CDN origin with immutable content-hash caching and CORS support.',
  cdnUrl: 'CDN origin URL',
  cdnUrlHint:
    'Optional http:// or https:// base URL (e.g. https://cdn.example.com). Empty serves from the platform origin.',
  cdnReset: 'CDN URL reset to default.',
  audit: { image_set: 'Set a branding image', image_delete: 'Removed a branding image' },
  settings: {
    sections: { branding: 'Branding' },
    fields: {
      branding: {
        primary: 'Colour',
        primary_dark: 'Colour in the dark',
        cdn_url: 'CDN origin URL',
      },
    },
    hints: {
      branding: {
        cdn_url:
          'Optional CDN origin URL for branding images (e.g. https://cdn.example.com); empty serves from the platform origin.',
      },
    },
  },
}
