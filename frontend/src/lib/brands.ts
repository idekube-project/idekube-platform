import {
  siAuth0,
  siDiscord,
  siForgejo,
  siGitea,
  siGithub,
  siGitlab,
  siGoogle,
  siKeycloak,
  siMattermost,
  siOkta,
} from 'simple-icons'
import { h, type FunctionalComponent } from 'vue'

/** The services whose marks the UI shows, from Simple Icons. */
export const brands = {
  github: siGithub,
  gitlab: siGitlab,
  gitea: siGitea,
  forgejo: siForgejo,
  google: siGoogle,
  keycloak: siKeycloak,
  okta: siOkta,
  auth0: siAuth0,
  discord: siDiscord,
  mattermost: siMattermost,
}

export type Brand = keyof typeof brands

/**
 * The service something names, from what people call it or where it is,
 * e.g. a provider "Forgejo (lab)" or an issuer https://gitlab.example.org;
 * the first that names one wins.
 */
export function brandOf(...names: (string | null | undefined)[]): Brand | undefined {
  for (const name of names) {
    const text = name?.toLowerCase() ?? ''
    const found = (Object.keys(brands) as Brand[]).find((brand) => text.includes(brand))
    if (found) return found
  }
  return undefined
}

const marks = new Map<Brand, FunctionalComponent>()

/**
 * A service's mark as an icon, drawn in the current colour, sized as the
 * icons of lucide are where they sit.
 */
export function mark(brand: Brand): FunctionalComponent {
  let icon = marks.get(brand)
  if (!icon) {
    const { path } = brands[brand]
    icon = (_, { attrs }) =>
      h('svg', { viewBox: '0 0 24 24', fill: 'currentColor', 'aria-hidden': 'true', ...attrs }, [
        h('path', { d: path }),
      ])
    marks.set(brand, icon)
  }
  return icon
}
