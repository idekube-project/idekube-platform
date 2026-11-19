package git

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"strings"

	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/modules/template"
	"github.com/idekube-project/idekube-platform/backend/modules/workspace"
	wsstore "github.com/idekube-project/idekube-platform/backend/modules/workspace/store"
	"github.com/idekube-project/idekube-platform/backend/plugins/git/store"
)

// A workspace clones at most this many repositories, its template's included.
const maxRepositories = 8

// Clone is a repository a workspace clones into its home when it starts.
type Clone struct {
	URL string `json:"url" maxLength:"512" pattern:"^https?://\\S+$" patternDescription:"an http(s) URL"`
	// A branch or tag; empty takes the default branch.
	Ref string `json:"ref,omitempty" maxLength:"255" pattern:"^[^\\s~^:?*\\[\\\\]*$" doc:"A branch or tag; empty takes the default branch."`
	// Where in the home directory; empty takes the repository's name.
	Dir string `json:"dir,omitempty" maxLength:"255" pattern:"^[A-Za-z0-9._-]+(/[A-Za-z0-9._-]+)*$" doc:"Where in the home directory; empty takes the repository's name."`
}

// dir is where a repository goes: as asked, or under its name.
func (c Clone) dir() string {
	if c.Dir != "" {
		return c.Dir
	}
	return strings.TrimSuffix(path.Base(strings.TrimRight(c.URL, "/")), ".git")
}

// checked finds what is wrong with repositories beyond their shape: too
// many, or two in the same place.
func checked(clones []Clone, room int) []template.Problem {
	var problems []template.Problem
	if len(clones) > room {
		problems = append(problems, template.Problem{Message: fmt.Sprintf("at most %d repositories are cloned", room), Severity: "error"})
	}
	seen := map[string]bool{}
	for i, c := range clones {
		dir := c.dir()
		for part := range strings.SplitSeq(dir, "/") {
			if part == "." || part == ".." {
				problems = append(problems, template.Problem{Path: fmt.Sprintf("%d.dir", i), Message: "must stay in the home directory", Severity: "error"})
			}
		}
		if seen[dir] {
			problems = append(problems, template.Problem{Path: fmt.Sprintf("%d.dir", i), Message: fmt.Sprintf("another repository goes to %s", dir), Severity: "error"})
		}
		seen[dir] = true
	}
	return problems
}

// field is `git:` in templates: the repositories every workspace clones.
var field = template.Field(Name, "git", func(clones []Clone) []template.Problem {
	return checked(clones, maxRepositories)
})

// Asked is what creating a workspace asks of the plugin.
type Asked struct {
	Repositories []Clone `json:"repositories" maxItems:"8"`
}

func (g *Git) contribution() workspace.Contribution {
	return workspace.Contribution{
		Plugin: Name, Key: "git",
		Admit: func(_ context.Context, _ *db.Tx, _ *authz.Principal, _ *wsstore.Workspace, spec template.Spec, raw json.RawMessage) error {
			if raw == nil {
				return nil
			}
			asked, err := decodeAsked(raw)
			if err != nil {
				return err
			}
			if problems := checked(asked.Repositories, maxRepositories); len(problems) > 0 {
				return apierr.Invalid("extensions.git.repositories.%s: %s", problems[0].Path, problems[0].Message)
			}
			return nil
		},
		Created: func(ctx context.Context, tx *db.Tx, w wsstore.Workspace, raw json.RawMessage) error {
			if raw == nil {
				return nil
			}
			asked, err := decodeAsked(raw)
			if err != nil {
				return err
			}
			q := store.New(tx)
			for i, c := range asked.Repositories {
				if err := q.AddRepository(ctx, store.AddRepositoryParams{
					WorkspaceID: w.ID, Position: int32(i), URL: c.URL, Ref: c.Ref, Dir: c.Dir,
				}); err != nil {
					return err
				}
			}
			return nil
		},
		Sidecar: g.served,
		Output:  g.described,
	}
}

func decodeAsked(raw json.RawMessage) (Asked, error) {
	var asked Asked
	if err := json.Unmarshal(raw, &asked); err != nil {
		return asked, apierr.Invalid("extensions.git: %v", err)
	}
	return asked, nil
}

// clones are what a workspace clones: its template's repositories, then those
// it was created with, the first one to take a directory winning.
func clones(ctx context.Context, q db.DBTX, ws workspace.Workspace) ([]Clone, error) {
	listed, _, err := template.Extract[[]Clone](ws.Workspace.Spec, "git")
	if err != nil {
		return nil, err
	}
	own, err := store.New(q).ListRepositories(ctx, []string{ws.Workspace.ID})
	if err != nil {
		return nil, err
	}
	for _, r := range own {
		listed = append(listed, Clone{URL: r.URL, Ref: r.Ref, Dir: r.Dir})
	}
	seen := map[string]bool{}
	var out []Clone
	for _, c := range listed {
		if !seen[c.dir()] {
			seen[c.dir()] = true
			out = append(out, c)
		}
	}
	return out, nil
}

// served has the sidecar clone the repositories and, in a workspace of its
// creator's personal team, give git the creator's credentials. In a team's
// workspace others may open, nobody's credentials are handed out.
func (g *Git) served(ctx context.Context, q db.DBTX, ws workspace.Workspace, cfg *workerv1.SidecarConfig) error {
	listed, err := clones(ctx, q, ws)
	if err != nil {
		return err
	}
	for i, c := range listed {
		cfg.Provision = append(cfg.Provision, &workerv1.Provision{
			Id: fmt.Sprintf("git-%d", i), Dir: c.dir(),
			Source: &workerv1.Provision_Git{Git: &workerv1.GitSource{Url: c.URL, Ref: c.Ref}},
		})
	}
	if !ws.Personal || ws.Workspace.CreatedBy == nil {
		return nil
	}
	cfg.GitCredentials, err = g.credentials(ctx, q, *ws.Workspace.CreatedBy)
	return err
}

type Described struct {
	Repositories []Clone `json:"repositories"`
}

// described tells which repositories workspaces were created with.
func (g *Git) described(ctx context.Context, q db.DBTX, ids []string) (map[string]any, error) {
	rows, err := store.New(q).ListRepositories(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := map[string]any{}
	for _, r := range rows {
		d, _ := out[r.WorkspaceID].(Described)
		d.Repositories = append(d.Repositories, Clone{URL: r.URL, Ref: r.Ref, Dir: r.Dir})
		out[r.WorkspaceID] = d
	}
	return out, nil
}
