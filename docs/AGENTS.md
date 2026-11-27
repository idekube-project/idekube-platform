# AGENTS.md

How the documentation is written and kept true, for whoever changes it,
person or agent. The repository's AGENTS.md applies here too.

## The site

`docs/docs` is the Docusaurus site at docs.idekube.io: what is there is
published (development/release.md says how), and `sidebars.ts` places every
page. A page links others by relative `.md` path; the build fails on a broken
link, anchor or image, or on a picture no page shows (`scripts/pictures.mjs`),
so `make docs` is the check.

| Page or directory | Who reads it | What it says |
|---|---|---|
| `introduction.md` | everyone, first | what the platform is and what it is made of |
| `getting-started/` | whoever installs the platform | installing, first sign-in, the local cluster |
| `administration/` | administrators of an installation | every page, setting and permission they act with |
| `using/` | people with workspaces | what they see and do, and why it behaves so |
| `plugins/` | administrators, then users | one page per plugin; a quick start where setup is long |
| `api.md` | whoever scripts the platform | the API's conventions, tokens and errors; the clients |
| `architecture/`, `development/` | contributors | how it works inside, and how to change it |

## Writing

- **What the code does, not what a commit says.** Read the handler, the
  settings struct, the English messages (`frontend/src/i18n/en.ts`, a module's
  `messages/en.ts`) and the chart's values as they are now. Every default,
  limit and unit comes from there.
- **Terse and exact.** Present tense, one fact per sentence, no marketing, no
  "simply". `using/` speaks to the reader as "you"; `administration/` names
  who may do what by permission.
- **Name things as the platform does.** A control or page in bold, as the
  English UI labels it: **Create workspace**, the **Workers** page, under
  Operations (the sidebar's groups are `nav.groups` in `en.ts`). A
  permission, setting, field, error code or audit action in backticks:
  `workspace:manage`, `teams.personal_quota`, `quota_exceeded.cpu`. An API
  call as `POST /v1/workspaces`.
- **Say what is no longer true by removing it.** A page describes the
  current release; history belongs in release notes.
- A state machine or a flow between components is a Mermaid diagram; a set
  of options with meanings is a table.

## Pictures

A picture earns its place where the layout is the point: a page people must
find something on, a form they fill in. It never replaces the words.

- Every picture of IDEKube under `docs/docs/**/img/` is taken by a **shot**
  in `e2e/shots/`, named by its path: `shot('using/img/volumes.png', ...)`.
  Never commit a screenshot of the platform taken by hand. Pictures of other
  products, such as Canvas in the Canvas quick start, are taken by hand,
  even where IDEKube shows inside them; when that part of IDEKube changes,
  say the picture is out of date rather than leave it unsaid.
- A shot signs in as an account of `e2e/accounts.yaml`: the user's guide as
  `lena-lead` working in `vision-lab`, the administrator's as `ada-admin`.
  It makes what it shows through `scene`, whose names are the same every
  run, and waits for what the picture is about before it returns. Leave
  nothing on those two accounts: a token or a workspace made by hand there
  shows up in the next pictures.
- `e2e/lib/shots.ts` writes what differs between runs and installations as
  one value: hosts as `example.com`, development versions as `dev`, every
  time as `5 min. ago` or `Jan 15, 2026, 9:00:00 AM`. A picture that is
  rewritten on every run shows something else that varies: add it there.
- `make docs.shots` retakes them from the `make minikube.up` installation
  (1280×800, light, `en-US`, UTC) and rewrites only those that no longer
  match. `SHOTS=<path>` narrows the run; `UPDATE=all` retakes even what
  changed too little to notice, as a renamed label. The installation must
  run the code being documented: `GET /v1/meta` answers its version,
  `dev-<time>-<commit>`, `-dirty` when built with uncommitted changes. When
  in doubt, `make minikube.up` first.
- Fonts come from the machine, so pictures are taken on Linux with Chrome;
  elsewhere every picture would be rewritten.
- Look at every picture you retake before committing it.

## Keeping it current

A change people see, in the UI, the API, a setting, a permission or the
chart, updates the page that describes it and its pictures in the same
change. Find the page by what the change is named in it: the settings
section, the permission, the API path, the UI label before and after. A
feature no page describes gets a section, or a page placed in `sidebars.ts`.

The docs-keeper (`docs/SOUL.md`) brings the documentation up to the code
for a range of commits when a change slipped through.
