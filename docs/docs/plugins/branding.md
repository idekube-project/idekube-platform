---
title: Branding
---

The Branding plugin dresses the platform as an installation's own: its name, the colour of its buttons, links and highlights in each theme, its logo, the favicon of the browser's tab, a backdrop behind the sign-in page and one behind every other page. Turn it on on the **Plugins** page, then set it on the **Branding** page of the administration, which takes `settings:write`.

## Name and colours

The name is the platform's `site_name`, which titles the tab, the sidebar, the sign-in page and emails; the page edits it with the rest and provides a reset action to return it to the platform default (`IDEKube` or the deployment setting). The colours are the `branding` settings section:

| Field | Meaning |
|---|---|
| `primary` | The colour in the light theme, as `#rrggbb`; empty keeps the platform's. |
| `primary_dark` | In the dark theme; empty lightens `primary`. |

Text on the colour is dark or white, whichever reads. The sign-in page's glow follows the colour too.

## Images

| Image | Shown | At most |
|---|---|---|
| Logo | In the sidebar and on the sign-in page, in a square. | 512 KiB |
| Favicon | In the browser's tab. | 256 KiB |
| Sign-in backdrop | Behind the sign-in page, covering it. | 4 MiB |
| Backdrop | Behind every page once signed in, covering it, under a veil of the theme's background so that what is on it stays legible in both themes. | 4 MiB |

Uploading a logo opens an interactive zoom and crop dialog with drag-to-pan, zoom slider and wheel controls, live square/sidebar/circular previews, and a crop reset button, exporting a 512×512 image within the 512 KiB limit (SVG logos may also be uploaded directly without rasterizing). An existing logo can be re-cropped via **Adjust**, and any uploaded branding image can be restored to the platform default via **Reset** (`DELETE /v1/branding/images/<name>`).

They may be PNG, JPEG, GIF, WebP, SVG or ICO; what they are is read from their bytes. They are kept in the database and served at `/v1/branding/images/<name>`, a path the UI is told with the image's version, so browsers cache them for good and fetch them again only once they change. An SVG is served with a policy that lets it run nothing should someone open it on its own. Setting and removing them is audited as `branding.image_set` and `branding.image_delete`.

The browser keeps what it last showed and paints it before the page loads, so the platform's own colours do not flash at each visit.

## Turning it off

The platform looks as it always does at once; the colours and images are kept for when it is turned on again.
