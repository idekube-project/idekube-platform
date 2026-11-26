package git

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"strings"

	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/logging"
	"github.com/idekube-project/idekube-platform/backend/modules/template"
	"github.com/idekube-project/idekube-platform/backend/modules/workspace"
	"github.com/idekube-project/idekube-platform/backend/plugins/git/store"
)

const (
	// A workspace clones at most this many repositories, its template's included.
	maxRepositories = 8
	ModeRW          = "rw"
	ModeRO          = "ro"
	ModeCloneOnly   = "clone_only"
)

var dirPattern = regexp.MustCompile(`^/?[A-Za-z0-9._-]+(/[A-Za-z0-9._-]+)*$`)

// System top-level directories that repositories may never target.
var blockedAbsoluteTop = map[string]bool{
	"bin": true, "boot": true, "dev": true, "etc": true,
	"lib": true, "lib32": true, "lib64": true, "libx32": true,
	"lost+found": true, "proc": true, "root": true, "run": true,
	"sbin": true, "sys": true, "tmp": true, "usr": true, "var": true,
}

// Clone is a repository a workspace clones when it starts, either into its
// home directory (relative dir) or under a mounted volume (absolute dir).
type Clone struct {
	URL     string `json:"url" maxLength:"512" pattern:"^https?://\\S+$" patternDescription:"an http(s) URL"`
	Ref     string `json:"ref,omitempty" maxLength:"255" pattern:"^[^\\s~^:?*\\[\\\\]*$" doc:"A branch or tag; empty takes the default branch." patternDescription:"a branch or tag"`
	Dir     string `json:"dir,omitempty" maxLength:"255" pattern:"^/?[A-Za-z0-9._-]+(/[A-Za-z0-9._-]+)*$" doc:"Where to clone: relative to the home directory (e.g. projects/app) or an absolute path under a mounted volume (e.g. /mnt/data/app); empty takes the repository's name under home." patternDescription:"a relative path or safe absolute mount path"`
	Mode    string `json:"mode,omitempty" enum:"rw,ro,clone_only" doc:"Credential access mode: rw (read-write, default), ro (read-only push guard), or clone_only (used once for initial clone, never exposed at runtime)."`
	Shallow bool   `json:"shallow,omitempty" doc:"Clone only the latest commit (--depth 1)."`
}

func (c Clone) effectiveMode() string {
	if c.Mode == "" {
		return ModeRW
	}
	return c.Mode
}

func validMode(mode string) bool {
	return mode == "" || mode == ModeRW || mode == ModeRO || mode == ModeCloneOnly
}

// dir is where a repository goes: as asked, or under its name.
func (c Clone) dir() string {
	if c.Dir != "" {
		return c.Dir
	}
	return strings.TrimSuffix(path.Base(strings.TrimRight(c.URL, "/")), ".git")
}

// validateDir checks that a target directory is safe against shell injection,
// path traversal and sensitive system locations.
func validateDir(dir string) string {
	if dir == "" || len(dir) > 255 || !dirPattern.MatchString(dir) {
		return "must be a relative path or safe absolute mount path"
	}
	abs := strings.HasPrefix(dir, "/")
	parts := strings.Split(strings.TrimPrefix(dir, "/"), "/")
	for _, part := range parts {
		if part == "" || part == "." || part == ".." {
			return "must not contain . or .. path segments"
		}
	}
	if !abs {
		return ""
	}
	if blockedAbsoluteTop[parts[0]] {
		return fmt.Sprintf("cannot target system path /%s", parts[0])
	}
	if len(parts) < 2 {
		return "absolute path must be a subdirectory under a mount point (e.g. /data/repo)"
	}
	if parts[0] == "home" && len(parts) < 3 {
		return "absolute path under /home must be a subdirectory inside a home directory"
	}
	return ""
}

// step names the step that clones it, after where it goes, which no other
// repository of the workspace takes: what the workspace shows of it finds
// how its clone went by that name.
func (c Clone) step() string {
	return "git-" + strings.ReplaceAll(c.dir(), "/", "-")
}

// checked finds what is wrong with repositories beyond their shape: too
// many, disallowed URLs, unsafe directories, invalid modes, or two in the same place.
func checked(clones []Clone, room int, allowHTTP bool) []template.Problem {
	var problems []template.Problem
	if len(clones) > room {
		problems = append(problems, template.Problem{Message: fmt.Sprintf("at most %d repositories are cloned", room), Severity: "error"})
	}
	seen := map[string]bool{}
	for i, c := range clones {
		if err := validateCloneURL(c.URL, allowHTTP); err != nil {
			problems = append(problems, template.Problem{Path: fmt.Sprintf("%d.url", i), Message: err.Error(), Severity: "error"})
		}
		if !validMode(c.Mode) {
			problems = append(problems, template.Problem{Path: fmt.Sprintf("%d.mode", i), Message: "must be rw, ro, or clone_only", Severity: "error"})
		}
		dir := c.dir()
		if msg := validateDir(dir); msg != "" {
			problems = append(problems, template.Problem{Path: fmt.Sprintf("%d.dir", i), Message: msg, Severity: "error"})
			continue
		}
		if seen[c.step()] {
			problems = append(problems, template.Problem{Path: fmt.Sprintf("%d.dir", i), Message: fmt.Sprintf("another repository goes to %s", dir), Severity: "error"})
		}
		seen[c.step()] = true
	}
	return problems
}

// validateUserRepositories checks user-provided repositories against both
// themselves and the workspace's template repositories, enforcing maxRepositories
// across the combined set, URL security rules, and rejecting colliding target directories.
func validateUserRepositories(spec json.RawMessage, userRepos []Clone, fieldPrefix string, allowHTTP bool) error {
	for i, c := range userRepos {
		if err := validateCloneURL(c.URL, allowHTTP); err != nil {
			return urlAPIError(fmt.Sprintf("%s.%d.url", fieldPrefix, i), err)
		}
	}
	var tplRepos []Clone
	if len(spec) > 0 {
		var err error
		tplRepos, _, err = template.Extract[[]Clone](spec, "git")
		if err != nil {
			return err
		}
	}
	room := max(0, maxRepositories-len(tplRepos))
	if problems := checked(userRepos, room, allowHTTP); len(problems) > 0 {
		p := problems[0]
		if p.Path == "" {
			return apierr.Invalid("%s: %s", fieldPrefix, p.Message)
		}
		return apierr.Invalid("%s.%s: %s", fieldPrefix, p.Path, p.Message)
	}
	tplSteps := make(map[string]bool, len(tplRepos))
	for _, c := range tplRepos {
		tplSteps[c.step()] = true
	}
	for i, c := range userRepos {
		if tplSteps[c.step()] {
			return apierr.Invalid("%s.%d.dir: another repository goes to %s", fieldPrefix, i, c.dir())
		}
	}
	return nil
}

// RepositoriesUpdate replaces the user-added repositories cloned into a workspace.
type RepositoriesUpdate struct {
	Repositories []Clone `json:"repositories" maxItems:"8" doc:"Repositories to clone besides the template's; removing one stops syncing it without deleting files on disk."`
}

// field is `git:` in templates: the repositories every workspace clones.
func (g *Git) field() template.Extension {
	return template.Field(Name, "git", func(clones []Clone) []template.Problem {
		return checked(clones, maxRepositories, g.allowInsecureHTTP())
	})
}

// Asked is what creating a workspace asks of the plugin.
type Asked struct {
	Repositories []Clone `json:"repositories" maxItems:"8"`
}

func (g *Git) contribution() workspace.Contribution {
	return workspace.Extend(workspace.Contribution{Plugin: Name, Provision: g.served}, workspace.Extension[Asked, Described]{
		Key: "git",
		Admit: func(_ context.Context, _ *db.Tx, a *workspace.Admission, asked *Asked) error {
			allowHTTP := g.allowInsecureHTTP()
			if len(a.Spec) > 0 {
				tplRepos, _, err := template.Extract[[]Clone](a.Spec, "git")
				if err != nil {
					return err
				}
				for i, c := range tplRepos {
					if err := validateCloneURL(c.URL, allowHTTP); err != nil {
						return urlAPIError(fmt.Sprintf("template.git.%d.url", i), err)
					}
				}
			}
			if asked == nil {
				return nil
			}
			return validateUserRepositories(a.Spec, asked.Repositories, "extensions.git.repositories", allowHTTP)
		},
		Created: func(ctx context.Context, tx *db.Tx, w workspace.Seen, asked *Asked) error {
			if asked == nil {
				return nil
			}
			q := store.New(tx)
			for i, c := range asked.Repositories {
				if err := q.AddRepository(ctx, store.AddRepositoryParams{
					WorkspaceID: w.ID, Position: int32(i), URL: c.URL, Ref: c.Ref, Dir: c.Dir,
					Mode: c.effectiveMode(), Shallow: c.Shallow,
				}); err != nil {
					return err
				}
			}
			return nil
		},
		Output: g.described,
	})
}

// clones are what a workspace clones: its template's repositories, then those
// it was created with, the first one to take a directory winning.
func clones(ctx context.Context, q db.DBTX, ws workspace.Seen) ([]Clone, error) {
	listed, _, err := template.Extract[[]Clone](ws.Spec, "git")
	if err != nil {
		return nil, err
	}
	own, err := store.New(q).ListRepositories(ctx, []string{ws.ID})
	if err != nil {
		return nil, err
	}
	for _, r := range own {
		listed = append(listed, Clone{URL: r.URL, Ref: r.Ref, Dir: r.Dir, Mode: r.Mode, Shallow: r.Shallow})
	}
	seen := map[string]bool{}
	var out []Clone
	for _, c := range listed {
		if !seen[c.step()] {
			seen[c.step()] = true
			out = append(out, c)
		}
	}
	return out, nil
}

// served has the sidecar clone the repositories and, in a workspace of its
// creator's own personal team, gives the sidecar repo-scoped credentials for
// those repositories alone. Anywhere others may open the workspace, or when no
// repositories are attached, no credentials are handed out.
func (g *Git) served(ctx context.Context, q db.DBTX, ws workspace.Seen, p *workspace.Provisioning) error {
	listed, err := clones(ctx, q, ws)
	if err != nil {
		return err
	}
	allowHTTP := g.allowInsecureHTTP()
	allowed := make([]Clone, 0, len(listed))
	for _, c := range listed {
		if err := validateCloneURL(c.URL, allowHTTP); err != nil {
			// Do not log c.URL in case a legacy row carries embedded userinfo.
			logging.For("git").WarnContext(ctx, "skipping disallowed repository URL", "workspace", ws.ID, "dir", c.dir(), "error", err)
			continue
		}
		allowed = append(allowed, c)
		p.CloneWith(c.step(), c.dir(), c.URL, c.Ref, workspace.GitCloneOptions{
			Mode:    c.effectiveMode(),
			Shallow: c.Shallow,
		})
	}
	if !ws.CreatorsOwn {
		return nil
	}
	creds, name, email, err := g.repoCredentials(ctx, q, *ws.Creator, allowed, allowHTTP)
	if err != nil {
		return err
	}
	for _, cred := range creds {
		p.GitRepoCredential(cred)
	}
	p.GitIdentity(name, email)
	return nil
}

type Described struct {
	Repositories []Clone `json:"repositories"`
}

// described tells which repositories workspaces were created with.
func (g *Git) described(ctx context.Context, q db.DBTX, ids []string) (map[string]Described, error) {
	rows, err := store.New(q).ListRepositories(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := map[string]Described{}
	for _, r := range rows {
		d := out[r.WorkspaceID]
		d.Repositories = append(d.Repositories, Clone{
			URL: r.URL, Ref: r.Ref, Dir: r.Dir, Mode: r.Mode, Shallow: r.Shallow,
		})
		out[r.WorkspaceID] = d
	}
	return out, nil
}
