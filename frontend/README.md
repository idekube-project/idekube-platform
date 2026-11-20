# IDEKube frontend

Single-page console for IDEKube Platform: Vue 3, TypeScript, Vite, TanStack Query, vue-i18n,
Tailwind CSS v4 and shadcn-vue (on Reka UI). The production build is static files; the API is expected on the
same origin under `/v1`.

## Commands

```shell
pnpm install
pnpm dev         # Vite on :5173, proxies /v1 to http://127.0.0.1:8080
pnpm build       # static files in dist/
pnpm typecheck   # vue-tsc
pnpm lint        # eslint
pnpm format      # prettier
pnpm test        # vitest
pnpm gen:api     # regenerate src/api/schema.ts from ../backend/openapi.json
```

Run `pnpm gen:api` after the backend API changes and commit the result. Request and response
types are never written by hand.

## Structure

```
src/
  api/          generated schema, openapi-fetch client, token store, shared queries
  components/
    ui/         shadcn-vue components, added by its CLI and owned here
    common/     what the app composes of them: fields, selects, dialogs, tables
    *.vue       app shell, FormPage/FormSection (shell of every create/edit page), feature components
  composables/  permissions, URL-backed list state, mutations with toasts, confirm, theme
  i18n/         en, zh, fr messages and API error translation
  lib/          pure logic: formatting, permissions, JSON-schema form mapping, phases
  pages/        one component per route; *Edit.vue serve both /new and /:id/edit
  styles/       design tokens (tokens.css), brand palettes (palettes.css), the Tailwind theme (main.css)
```

## Conventions

- Create and edit flows are full pages built from `FormPage` and `FormSection`; a new option is
  a new field or section there, and `useDraft` guards unsaved changes.
- Server state lives in TanStack Query. Filters, search and pagination live in the URL query.
- UI is gated by the permissions from `GET /v1/users/me`, never by role name.
- The access token stays in memory; the rotating refresh token is in `localStorage` and is
  refreshed single-flight (`src/api/auth.ts`).
- Every user-facing string is translated in all three locales; a test enforces identical keys.
- Colours come from the tokens in `src/styles/tokens.css`, defined for the light and dark themes.
