package client

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
)

func splitTeamRef(ref, defaultTeam string) (teamPart, namePart string) {
	if t, n, ok := strings.Cut(ref, "/"); ok && t != "" && n != "" {
		return t, n
	}
	return defaultTeam, ref
}

const (
	resolvePageSize  = 200
	resolveMaxOffset = 100000
)

// listAllPages paginates through every matching page of a list endpoint so
// exact-name resolution cannot miss a collision beyond the first page.
func listAllPages[T any](fetch func(offset int) (Page[T], error)) ([]T, error) {
	var all []T
	offset := 0
	for {
		page, err := fetch(offset)
		if err != nil {
			return nil, err
		}
		all = append(all, page.Items...)
		offset += len(page.Items)
		if len(page.Items) == 0 {
			break
		}
		if page.Total > 0 {
			if int64(offset) >= page.Total {
				break
			}
		} else if len(page.Items) < resolvePageSize {
			break
		}
		if offset >= resolveMaxOffset {
			return nil, fmt.Errorf("too many matching results (%d); narrow the query or specify team/name or ID", page.Total)
		}
	}
	return all, nil
}

// ResolveTeam resolves a team UUID, "personal", or exact team name to its UUID.
func (c *Client) ResolveTeam(ctx context.Context, ref string) (uuid.UUID, error) {
	ref = strings.TrimSpace(ref)
	if id, err := uuid.Parse(ref); err == nil {
		return id, nil
	}
	if strings.EqualFold(ref, "personal") {
		me, err := c.Me(ctx)
		if err != nil {
			return uuid.Nil, err
		}
		if me.PersonalTeamID == nil {
			return uuid.Nil, fmt.Errorf("account %s has no personal team", me.Username)
		}
		return *me.PersonalTeamID, nil
	}
	findIn := func(allTeams bool) (uuid.UUID, bool, error) {
		items, err := listAllPages(func(offset int) (Page[Team], error) {
			return c.ListTeams(ctx, ListOptions{Limit: resolvePageSize, Offset: offset, Q: ref, All: allTeams}, "")
		})
		if err != nil {
			return uuid.Nil, false, err
		}
		var matches []Team
		seen := map[uuid.UUID]struct{}{}
		for _, t := range items {
			if _, dup := seen[t.ID]; dup {
				continue
			}
			if strings.EqualFold(t.Name, ref) {
				seen[t.ID] = struct{}{}
				matches = append(matches, t)
			}
		}
		if len(matches) == 1 {
			return matches[0].ID, true, nil
		}
		if len(matches) > 1 {
			return uuid.Nil, false, fmt.Errorf("team %q is ambiguous; pass its UUID", ref)
		}
		return uuid.Nil, false, nil
	}
	id, found, err := findIn(false)
	if err != nil {
		return uuid.Nil, err
	}
	if found {
		return id, nil
	}
	if id, found, err := findIn(true); err == nil && found {
		return id, nil
	} else if err != nil && strings.Contains(err.Error(), "ambiguous") {
		return uuid.Nil, err
	}
	return uuid.Nil, fmt.Errorf("team %q not found", ref)
}

// ResolveWorkspace resolves a workspace ID, name, or "team/name" reference.
func (c *Client) ResolveWorkspace(ctx context.Context, ref, defaultTeam string) (Workspace, error) {
	ref = strings.TrimSpace(ref)
	if !strings.Contains(ref, "/") {
		if ws, err := c.GetWorkspace(ctx, ref); err == nil {
			return ws, nil
		} else if !IsNotFound(err) {
			return Workspace{}, err
		}
	}
	teamRef, name := splitTeamRef(ref, defaultTeam)
	var teamID *uuid.UUID
	if teamRef != "" {
		id, err := c.ResolveTeam(ctx, teamRef)
		if err != nil {
			return Workspace{}, err
		}
		teamID = &id
	}
	items, err := listAllPages(func(offset int) (Page[Workspace], error) {
		return c.ListWorkspaces(ctx, WorkspaceListOptions{
			ListOptions: ListOptions{Limit: resolvePageSize, Offset: offset, Q: name},
			TeamID:      teamID,
		})
	})
	if err != nil {
		return Workspace{}, err
	}
	var matches []Workspace
	seen := map[string]struct{}{}
	for _, ws := range items {
		if _, dup := seen[ws.ID]; dup {
			continue
		}
		if ws.ID == name || strings.EqualFold(ws.Name, name) {
			seen[ws.ID] = struct{}{}
			matches = append(matches, ws)
		}
	}
	if len(matches) == 1 {
		return matches[0], nil
	}
	if len(matches) > 1 {
		// Prefer personal workspace when no explicit team was given.
		if teamRef == "" {
			var personal []Workspace
			for _, ws := range matches {
				if ws.Personal {
					personal = append(personal, ws)
				}
			}
			if len(personal) == 1 {
				return personal[0], nil
			}
		}
		teams := make([]string, len(matches))
		for i, m := range matches {
			teams[i] = m.TeamName + "/" + m.Name + " (" + m.ID + ")"
		}
		return Workspace{}, fmt.Errorf("workspace %q is ambiguous across teams: %s", name, strings.Join(teams, ", "))
	}
	return Workspace{}, fmt.Errorf("workspace %q not found", ref)
}

// ResolveVolume resolves a volume ID, name, or "team/name" reference.
func (c *Client) ResolveVolume(ctx context.Context, ref, defaultTeam string) (Volume, error) {
	ref = strings.TrimSpace(ref)
	if !strings.Contains(ref, "/") {
		if vol, err := c.GetVolume(ctx, ref); err == nil {
			return vol, nil
		} else if !IsNotFound(err) {
			return Volume{}, err
		}
	}
	teamRef, name := splitTeamRef(ref, defaultTeam)
	var teamID *uuid.UUID
	if teamRef != "" {
		id, err := c.ResolveTeam(ctx, teamRef)
		if err != nil {
			return Volume{}, err
		}
		teamID = &id
	}
	items, err := listAllPages(func(offset int) (Page[Volume], error) {
		return c.ListVolumes(ctx, VolumeListOptions{
			ListOptions: ListOptions{Limit: resolvePageSize, Offset: offset, Q: name},
			TeamID:      teamID,
		})
	})
	if err != nil {
		return Volume{}, err
	}
	var matches []Volume
	seen := map[string]struct{}{}
	for _, v := range items {
		if _, dup := seen[v.ID]; dup {
			continue
		}
		if v.ID == name || strings.EqualFold(v.Name, name) {
			seen[v.ID] = struct{}{}
			matches = append(matches, v)
		}
	}
	if len(matches) == 1 {
		return matches[0], nil
	}
	if len(matches) > 1 {
		return Volume{}, fmt.Errorf("volume %q is ambiguous; specify team/name or its ID", name)
	}
	return Volume{}, fmt.Errorf("volume %q not found", ref)
}

// ResolveCluster resolves a cluster ID, name, or "team/name" reference.
func (c *Client) ResolveCluster(ctx context.Context, ref, defaultTeam string) (Cluster, error) {
	ref = strings.TrimSpace(ref)
	if !strings.Contains(ref, "/") {
		if cl, err := c.GetCluster(ctx, ref); err == nil {
			return cl, nil
		} else if !IsNotFound(err) {
			return Cluster{}, err
		}
	}
	teamRef, name := splitTeamRef(ref, defaultTeam)
	var teamID *uuid.UUID
	if teamRef != "" {
		id, err := c.ResolveTeam(ctx, teamRef)
		if err != nil {
			return Cluster{}, err
		}
		teamID = &id
	}
	items, err := listAllPages(func(offset int) (Page[Cluster], error) {
		return c.ListClusters(ctx, ClusterListOptions{
			ListOptions: ListOptions{Limit: resolvePageSize, Offset: offset, Q: name},
			TeamID:      teamID,
		})
	})
	if err != nil {
		return Cluster{}, err
	}
	var matches []Cluster
	seen := map[string]struct{}{}
	for _, cl := range items {
		if _, dup := seen[cl.ID]; dup {
			continue
		}
		if cl.ID == name || strings.EqualFold(cl.Name, name) {
			seen[cl.ID] = struct{}{}
			matches = append(matches, cl)
		}
	}
	if len(matches) == 1 {
		return matches[0], nil
	}
	if len(matches) > 1 {
		return Cluster{}, fmt.Errorf("cluster %q is ambiguous; specify team/name or its ID", name)
	}
	return Cluster{}, fmt.Errorf("cluster %q not found", ref)
}

// ResolveTemplate resolves a template UUID, name, or "team/name" reference.
func (c *Client) ResolveTemplate(ctx context.Context, ref, defaultTeam string) (Template, error) {
	ref = strings.TrimSpace(ref)
	if id, err := uuid.Parse(ref); err == nil {
		return c.GetTemplate(ctx, id)
	}
	teamRef, name := splitTeamRef(ref, defaultTeam)
	var teamID *uuid.UUID
	if teamRef != "" {
		id, err := c.ResolveTeam(ctx, teamRef)
		if err != nil {
			return Template{}, err
		}
		teamID = &id
	}
	items, err := listAllPages(func(offset int) (Page[Template], error) {
		return c.ListTemplates(ctx, TemplateListOptions{
			ListOptions: ListOptions{Limit: resolvePageSize, Offset: offset, Q: name},
			TeamID:      teamID,
		})
	})
	if err != nil {
		return Template{}, err
	}
	var matches []Template
	seen := map[uuid.UUID]struct{}{}
	for _, t := range items {
		if _, dup := seen[t.ID]; dup {
			continue
		}
		if strings.EqualFold(t.Name, name) {
			seen[t.ID] = struct{}{}
			matches = append(matches, t)
		}
	}
	if len(matches) == 1 {
		return matches[0], nil
	}
	if len(matches) > 1 {
		// Prefer a global/public template if exact match exists.
		for _, m := range matches {
			if m.TeamID == nil {
				return m, nil
			}
		}
		return Template{}, fmt.Errorf("template %q is ambiguous; pass its UUID or team/name", name)
	}
	return Template{}, fmt.Errorf("template %q not found", ref)
}

// ResolveWorker resolves a worker UUID or name.
func (c *Client) ResolveWorker(ctx context.Context, ref string) (Worker, error) {
	ref = strings.TrimSpace(ref)
	if id, err := uuid.Parse(ref); err == nil {
		return c.GetWorker(ctx, id)
	}
	workers, err := c.ListWorkers(ctx, ref)
	if err != nil {
		return Worker{}, err
	}
	for _, w := range workers {
		if strings.EqualFold(w.Name, ref) {
			return w, nil
		}
	}
	return Worker{}, fmt.Errorf("worker %q not found", ref)
}

// ResolveLocation resolves a placement worker UUID or name for unprivileged callers.
func (c *Client) ResolveLocation(ctx context.Context, ref string) (uuid.UUID, error) {
	ref = strings.TrimSpace(ref)
	if id, err := uuid.Parse(ref); err == nil {
		return id, nil
	}
	locs, err := c.Locations(ctx)
	if err != nil {
		return uuid.Nil, err
	}
	for _, l := range locs {
		if strings.EqualFold(l.Name, ref) {
			return l.ID, nil
		}
	}
	return uuid.Nil, fmt.Errorf("worker location %q not found", ref)
}

// WaitWorkspace polls until workspace id reaches one of targetPhases or ctx ends.
func (c *Client) WaitWorkspace(ctx context.Context, id string, targetPhases ...string) (Workspace, error) {
	delay := 400 * time.Millisecond
	for {
		ws, err := c.GetWorkspace(ctx, id)
		if err != nil {
			return Workspace{}, err
		}
		if slices.Contains(targetPhases, ws.Phase) {
			return ws, nil
		}
		if ws.Phase == "failed" && !slices.Contains(targetPhases, "failed") {
			reason := ws.StatusMessage
			if ws.StatusCode != "" {
				reason = ws.StatusCode + ": " + reason
			}
			return ws, fmt.Errorf("workspace %s entered failed phase (%s)", ws.Name, strings.TrimSpace(reason))
		}
		if slices.Contains(targetPhases, "running") && ws.Desired == "stopped" && ws.Phase == "stopped" {
			return ws, fmt.Errorf("workspace %s stopped while waiting for running (%s)", ws.Name, ws.StatusMessage)
		}
		select {
		case <-ctx.Done():
			return ws, fmt.Errorf("timed out waiting for workspace %s (current phase: %s): %w", ws.Name, ws.Phase, ctx.Err())
		case <-time.After(delay):
			if delay < 2*time.Second {
				delay = min(2*time.Second, delay*3/2)
			}
		}
	}
}

// WaitVolume polls until volume id reaches one of targetPhases or ctx ends.
func (c *Client) WaitVolume(ctx context.Context, id string, targetPhases ...string) (Volume, error) {
	delay := 400 * time.Millisecond
	for {
		vol, err := c.GetVolume(ctx, id)
		if err != nil {
			return Volume{}, err
		}
		if slices.Contains(targetPhases, vol.Phase) {
			return vol, nil
		}
		if (vol.Phase == "failed" || vol.Phase == "lost") && !slices.Contains(targetPhases, vol.Phase) {
			return vol, fmt.Errorf("volume %s entered %s phase (%s)", vol.Name, vol.Phase, vol.StatusMessage)
		}
		select {
		case <-ctx.Done():
			return vol, fmt.Errorf("timed out waiting for volume %s (current phase: %s): %w", vol.Name, vol.Phase, ctx.Err())
		case <-time.After(delay):
			if delay < 2*time.Second {
				delay = min(2*time.Second, delay*3/2)
			}
		}
	}
}
