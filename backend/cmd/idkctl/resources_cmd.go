package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"text/tabwriter"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/client"
)

func cmdVolume(ctx context.Context, env *cliEnv, args []string) error {
	sub := "ls"
	if len(args) > 0 {
		sub = args[0]
		args = args[1:]
	}
	c, defaultTeam, err := env.apiClient(true)
	if err != nil {
		return err
	}
	switch sub {
	case "ls", "list":
		fs := newFlagSet(env, "idkctl vol ls")
		query := fs.String("search", "", "Search query")
		all := fs.Bool("all", false, "All teams")
		if err := fs.Parse(args); err != nil {
			return err
		}
		var tid *uuid.UUID
		if defaultTeam != "" && !*all {
			id, err := c.ResolveTeam(ctx, defaultTeam)
			if err != nil {
				return err
			}
			tid = &id
		}
		page, err := c.ListVolumes(ctx, client.VolumeListOptions{
			ListOptions: client.ListOptions{Limit: 100, Q: *query, All: *all},
			TeamID:      tid,
		})
		if err != nil {
			return err
		}
		if env.quiet {
			for _, v := range page.Items {
				_, _ = fmt.Fprintln(env.stdout, v.ID)
			}
			return nil
		}
		return env.render(page.Items, func(w *tabwriter.Writer) {
			_, _ = fmt.Fprintln(w, "ID\tNAME\tTEAM\tSIZE\tCLASS\tSHARED\tPHASE")
			for _, v := range page.Items {
				_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%dMi\t%s\t%v\t%s\n",
					v.ID, v.Name, v.TeamName, v.SizeMB, v.Class, v.Shared, v.Phase)
			}
		})

	case "get", "inspect":
		if len(args) == 0 {
			return errors.New("usage: idkctl vol get <volume>")
		}
		vol, err := c.ResolveVolume(ctx, args[0], defaultTeam)
		if err != nil {
			return err
		}
		return env.render(vol, func(w *tabwriter.Writer) {
			_, _ = fmt.Fprintf(w, "ID:\t%s\nNAME:\t%s\nTEAM:\t%s\nSIZE:\t%d MiB\nCLASS:\t%s\nSHARED:\t%v\nPHASE:\t%s\n",
				vol.ID, vol.Name, vol.TeamName, vol.SizeMB, vol.Class, vol.Shared, vol.Phase)
		})

	case "create", "new":
		fs := newFlagSet(env, "idkctl vol create")
		size := fs.Int64("size", 1024, "Size in MiB")
		class := fs.String("class", "", "Storage class")
		shared := fs.Bool("shared", false, "Allow multiple simultaneous workspace mounts (RWX)")
		workerRef := fs.String("worker", "", "Worker name or UUID")
		if err := fs.Parse(args); err != nil {
			return err
		}
		if fs.NArg() == 0 {
			return errors.New("usage: idkctl vol create [--size 1024] [--shared] <name>")
		}
		in := client.VolumeCreate{Name: fs.Arg(0), SizeMB: *size, Class: *class, Shared: *shared}
		if defaultTeam != "" {
			tid, err := c.ResolveTeam(ctx, defaultTeam)
			if err != nil {
				return err
			}
			in.TeamID = &tid
		}
		if *workerRef != "" {
			wid, err := c.ResolveLocation(ctx, *workerRef)
			if err != nil {
				return err
			}
			in.WorkerID = &wid
		}
		vol, err := c.CreateVolume(ctx, in)
		if err != nil {
			return err
		}
		if env.quiet {
			_, err = fmt.Fprintln(env.stdout, vol.ID)
			return err
		}
		return env.render(vol, func(w *tabwriter.Writer) {
			_, _ = fmt.Fprintf(w, "Created volume %s (%s) — %d MiB\n", vol.Name, vol.ID, vol.SizeMB)
		})

	case "resize":
		if len(args) != 2 {
			return errors.New("usage: idkctl vol resize <volume> <new-size-mb>")
		}
		size, err := strconv.ParseInt(args[1], 10, 64)
		if err != nil {
			return err
		}
		vol, err := c.ResolveVolume(ctx, args[0], defaultTeam)
		if err != nil {
			return err
		}
		updated, err := c.UpdateVolume(ctx, vol.ID, client.VolumeUpdate{SizeMB: &size})
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(env.stdout, "Volume %s resized to %d MiB\n", updated.Name, updated.SizeMB)
		return err

	case "clone":
		fs := newFlagSet(env, "idkctl vol clone")
		size := fs.Int64("size", 0, "Size in MiB (defaults to source size)")
		if err := fs.Parse(args); err != nil {
			return err
		}
		if fs.NArg() != 2 {
			return errors.New("usage: idkctl vol clone <source-volume> <new-name>")
		}
		src, err := c.ResolveVolume(ctx, fs.Arg(0), defaultTeam)
		if err != nil {
			return err
		}
		in := client.VolumeClone{Name: fs.Arg(1)}
		if *size > 0 {
			in.SizeMB = size
		}
		cloned, err := c.CloneVolume(ctx, src.ID, in)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(env.stdout, "Cloning %s -> %s (%s)\n", src.Name, cloned.Name, cloned.ID)
		return err

	case "archive", "restore":
		if len(args) == 0 {
			return fmt.Errorf("usage: idkctl vol %s <volume>", sub)
		}
		vol, err := c.ResolveVolume(ctx, args[0], defaultTeam)
		if err != nil {
			return err
		}
		if sub == "archive" {
			vol, err = c.ArchiveVolume(ctx, vol.ID)
		} else {
			vol, err = c.RestoreVolume(ctx, vol.ID)
		}
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(env.stdout, "%s: %s\n", vol.Name, vol.Phase)
		return err

	case "share":
		fs := newFlagSet(env, "idkctl vol share")
		access := fs.String("access", "ro", "Share mode: ro or rw")
		if err := fs.Parse(args); err != nil {
			return err
		}
		if fs.NArg() != 2 {
			return errors.New("usage: idkctl vol share [--access ro|rw] <volume> <target-team>")
		}
		vol, err := c.ResolveVolume(ctx, fs.Arg(0), defaultTeam)
		if err != nil {
			return err
		}
		tid, err := c.ResolveTeam(ctx, fs.Arg(1))
		if err != nil {
			return err
		}
		_, err = c.ShareVolume(ctx, vol.ID, tid, *access)
		return err

	case "unshare":
		if len(args) != 2 {
			return errors.New("usage: idkctl vol unshare <volume> <target-team>")
		}
		vol, err := c.ResolveVolume(ctx, args[0], defaultTeam)
		if err != nil {
			return err
		}
		tid, err := c.ResolveTeam(ctx, args[1])
		if err != nil {
			return err
		}
		return c.UnshareVolume(ctx, vol.ID, tid)

	case "rm", "delete":
		if len(args) == 0 {
			return errors.New("usage: idkctl vol rm <volume...>")
		}
		for _, ref := range args {
			vol, err := c.ResolveVolume(ctx, ref, defaultTeam)
			if err != nil {
				return err
			}
			if err := c.DeleteVolume(ctx, vol.ID); err != nil {
				return err
			}
			_, _ = fmt.Fprintf(env.stdout, "Deleted volume %s (%s)\n", vol.Name, vol.ID)
		}
		return nil

	default:
		return fmt.Errorf("unknown volume subcommand %q", sub)
	}
}

func cmdCluster(ctx context.Context, env *cliEnv, args []string) error {
	sub := "ls"
	if len(args) > 0 {
		sub = args[0]
		args = args[1:]
	}
	c, defaultTeam, err := env.apiClient(true)
	if err != nil {
		return err
	}
	switch sub {
	case "ls", "list":
		fs := newFlagSet(env, "idkctl cluster ls")
		query := fs.String("search", "", "Search query")
		all := fs.Bool("all", false, "All teams")
		if err := fs.Parse(args); err != nil {
			return err
		}
		var tid *uuid.UUID
		if defaultTeam != "" && !*all {
			id, err := c.ResolveTeam(ctx, defaultTeam)
			if err != nil {
				return err
			}
			tid = &id
		}
		page, err := c.ListClusters(ctx, client.ClusterListOptions{
			ListOptions: client.ListOptions{Limit: 100, Q: *query, All: *all},
			TeamID:      tid,
		})
		if err != nil {
			return err
		}
		return env.render(page.Items, func(w *tabwriter.Writer) {
			_, _ = fmt.Fprintln(w, "ID\tNAME\tTEAM\tNODES\tPHASE\tCPU/NODE\tMEM/NODE\tGPU/NODE")
			for _, cl := range page.Items {
				_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%d\t%s\t%dm\t%dMi\t%d\n",
					cl.ID, cl.Name, cl.TeamName, len(cl.Nodes), cl.Phase, cl.CPUm, cl.MemoryMB, cl.GPU)
			}
		})

	case "get", "inspect":
		if len(args) == 0 {
			return errors.New("usage: idkctl cluster get <cluster>")
		}
		cl, err := c.ResolveCluster(ctx, args[0], defaultTeam)
		if err != nil {
			return err
		}
		return env.render(cl, func(w *tabwriter.Writer) {
			_, _ = fmt.Fprintf(w, "ID:\t%s\nNAME:\t%s\nTEAM:\t%s\nPHASE:\t%s (desired: %s)\nNODES:\t%d\n",
				cl.ID, cl.Name, cl.TeamName, cl.Phase, cl.Desired, len(cl.Nodes))
			for _, n := range cl.Nodes {
				_, _ = fmt.Fprintf(w, "  [%d] %s (%s)\t%s\n", n.Rank, n.Name, n.WorkspaceID, n.Phase)
			}
		})

	case "create", "new":
		fs := newFlagSet(env, "idkctl cluster create")
		tplRef := fs.String("template", "", "Template UUID or name (required)")
		size := fs.Int64("size", 2, "Number of nodes (>= 2)")
		cpu := fs.Int64("cpu", 0, "CPU per node (millicores)")
		mem := fs.Int64("memory", 0, "Memory per node (MiB)")
		gpu := fs.Int64("gpu", -1, "GPUs per node")
		accel := fs.String("accelerator", "", "Accelerator class")
		noStart := fs.Bool("no-start", false, "Create stopped")
		if err := fs.Parse(args); err != nil {
			return err
		}
		if fs.NArg() == 0 || *tplRef == "" {
			return errors.New("usage: idkctl cluster create --template <tpl> --size <N> <name>")
		}
		tpl, err := c.ResolveTemplate(ctx, *tplRef, defaultTeam)
		if err != nil {
			return err
		}
		in := client.ClusterCreate{Name: fs.Arg(0), TemplateID: tpl.ID, Size: *size, Accelerator: *accel}
		if defaultTeam != "" {
			tid, err := c.ResolveTeam(ctx, defaultTeam)
			if err != nil {
				return err
			}
			in.TeamID = &tid
		}
		if *cpu > 0 {
			in.CPUm = cpu
		}
		if *mem > 0 {
			in.MemoryMB = mem
		}
		if *gpu >= 0 {
			in.GPU = gpu
		}
		if *noStart {
			s := false
			in.Start = &s
		}
		cl, err := c.CreateCluster(ctx, in)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(env.stdout, "Created cluster %s (%s) with %d nodes\n", cl.Name, cl.ID, len(cl.Nodes))
		return err

	case "scale":
		if len(args) != 2 {
			return errors.New("usage: idkctl cluster scale <cluster> <size>")
		}
		size, err := strconv.ParseInt(args[1], 10, 64)
		if err != nil {
			return err
		}
		cl, err := c.ResolveCluster(ctx, args[0], defaultTeam)
		if err != nil {
			return err
		}
		updated, err := c.UpdateCluster(ctx, cl.ID, client.ClusterUpdate{Size: &size})
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(env.stdout, "Scaled cluster %s to %d nodes\n", updated.Name, len(updated.Nodes))
		return err

	case "start", "stop":
		if len(args) == 0 {
			return fmt.Errorf("usage: idkctl cluster %s <cluster>", sub)
		}
		cl, err := c.ResolveCluster(ctx, args[0], defaultTeam)
		if err != nil {
			return err
		}
		if sub == "start" {
			cl, err = c.StartCluster(ctx, cl.ID)
		} else {
			cl, err = c.StopCluster(ctx, cl.ID)
		}
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(env.stdout, "%s: %s\n", cl.Name, cl.Phase)
		return err

	case "rm", "delete":
		if len(args) == 0 {
			return errors.New("usage: idkctl cluster rm <cluster>")
		}
		cl, err := c.ResolveCluster(ctx, args[0], defaultTeam)
		if err != nil {
			return err
		}
		return c.DeleteCluster(ctx, cl.ID)

	default:
		return fmt.Errorf("unknown cluster subcommand %q", sub)
	}
}

func readFileOrStdin(path string) (string, error) {
	if path == "-" {
		raw, err := io.ReadAll(os.Stdin)
		return string(raw), err
	}
	raw, err := os.ReadFile(path)
	return string(raw), err
}

func cmdTemplate(ctx context.Context, env *cliEnv, args []string) error {
	sub := "ls"
	if len(args) > 0 {
		sub = args[0]
		args = args[1:]
	}
	c, defaultTeam, err := env.apiClient(true)
	if err != nil {
		return err
	}
	switch sub {
	case "ls", "list":
		fs := newFlagSet(env, "idkctl template ls")
		query := fs.String("search", "", "Search query")
		scope := fs.String("scope", "", "Filter scope (available, own, all)")
		if err := fs.Parse(args); err != nil {
			return err
		}
		page, err := c.ListTemplates(ctx, client.TemplateListOptions{
			ListOptions: client.ListOptions{Limit: 100, Q: *query},
			Scope:       *scope,
		})
		if err != nil {
			return err
		}
		return env.render(page.Items, func(w *tabwriter.Writer) {
			_, _ = fmt.Fprintln(w, "ID\tNAME\tTEAM\tVISIBILITY\tENABLED\tPUBLISHED")
			for _, t := range page.Items {
				rev := "-"
				if t.Published != nil {
					rev = fmt.Sprintf("r%d", t.Published.Number)
				}
				teamName := t.TeamName
				if teamName == "" {
					teamName = "platform"
				}
				_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%v\t%s\n",
					t.ID, t.Name, teamName, t.Visibility, t.Enabled, rev)
			}
		})

	case "get", "inspect":
		if len(args) == 0 {
			return errors.New("usage: idkctl template get <template>")
		}
		tpl, err := c.ResolveTemplate(ctx, args[0], defaultTeam)
		if err != nil {
			return err
		}
		return env.render(tpl, nil)

	case "pull":
		if len(args) == 0 {
			return errors.New("usage: idkctl template pull <template> [output-file]")
		}
		tpl, err := c.ResolveTemplate(ctx, args[0], defaultTeam)
		if err != nil {
			return err
		}
		src := ""
		switch {
		case tpl.Open != nil:
			src = tpl.Open.Source
		case tpl.Published != nil:
			src = tpl.Published.Source
		default:
			return errors.New("template has no readable revision source")
		}
		if len(args) >= 2 && args[1] != "-" {
			return os.WriteFile(args[1], []byte(src), 0o644)
		}
		_, err = env.stdout.Write([]byte(src))
		return err

	case "check":
		if len(args) == 0 {
			return errors.New("usage: idkctl template check <file-or-->")
		}
		src, err := readFileOrStdin(args[0])
		if err != nil {
			return err
		}
		res, err := c.CheckTemplate(ctx, src)
		if err != nil {
			return err
		}
		if len(res.Problems) == 0 {
			_, err = fmt.Fprintln(env.stdout, "Template is valid.")
			return err
		}
		hasErr := false
		for _, p := range res.Problems {
			if p.Severity == "error" {
				hasErr = true
			}
			_, _ = fmt.Fprintf(env.stderr, "[%s] line %d (%s): %s\n", p.Severity, p.Line, p.Path, p.Message)
		}
		if hasErr {
			return errors.New("template validation failed")
		}
		return nil

	case "push":
		fs := newFlagSet(env, "idkctl template push")
		templateRef := fs.String("template", "", "Existing template UUID or name to update draft (creates new when omitted)")
		global := fs.Bool("global", false, "Create as a platform-wide template")
		submit := fs.Bool("submit", false, "Submit the draft revision immediately")
		if err := fs.Parse(args); err != nil {
			return err
		}
		if fs.NArg() == 0 {
			return errors.New("usage: idkctl template push [--template existing] [--submit] <file-or-->")
		}
		src, err := readFileOrStdin(fs.Arg(0))
		if err != nil {
			return err
		}
		var tpl client.Template
		if *templateRef == "" {
			in := client.TemplateCreate{Global: *global, Source: src}
			if !*global && defaultTeam != "" {
				tid, err := c.ResolveTeam(ctx, defaultTeam)
				if err != nil {
					return err
				}
				in.TeamID = &tid
			}
			tpl, err = c.CreateTemplate(ctx, in)
		} else {
			existing, err := c.ResolveTemplate(ctx, *templateRef, defaultTeam)
			if err != nil {
				return err
			}
			tpl, err = c.SaveTemplateDraft(ctx, existing.ID, src)
			if err != nil {
				return err
			}
		}
		if err != nil {
			return err
		}
		if *submit && tpl.Open != nil {
			tpl, err = c.SubmitTemplateRevision(ctx, tpl.ID, tpl.Open.Number)
			if err != nil {
				return err
			}
		}
		_, err = fmt.Fprintf(env.stdout, "Saved template %s (%s)\n", tpl.Name, tpl.ID)
		return err

	case "revisions":
		if len(args) == 0 {
			return errors.New("usage: idkctl template revisions <template>")
		}
		tpl, err := c.ResolveTemplate(ctx, args[0], defaultTeam)
		if err != nil {
			return err
		}
		revs, err := c.ListTemplateRevisions(ctx, tpl.ID)
		if err != nil {
			return err
		}
		return env.render(revs, func(w *tabwriter.Writer) {
			_, _ = fmt.Fprintln(w, "REVISION\tSTATUS\tAUTHOR\tREVIEWER\tUPDATED")
			for _, r := range revs {
				author, reviewer := "-", "-"
				if r.AuthorName != nil {
					author = *r.AuthorName
				}
				if r.ReviewerName != nil {
					reviewer = *r.ReviewerName
				}
				_, _ = fmt.Fprintf(w, "%d\t%s\t%s\t%s\t%s\n",
					r.Number, r.Status, author, reviewer, r.UpdatedAt.Format("2006-01-02 15:04"))
			}
		})

	case "submit", "approve", "reject":
		fs := newFlagSet(env, "idkctl template "+sub)
		note := fs.String("note", "", "Review note")
		if err := fs.Parse(args); err != nil {
			return err
		}
		if fs.NArg() != 2 {
			return fmt.Errorf("usage: idkctl template %s <template> <revision-number>", sub)
		}
		tpl, err := c.ResolveTemplate(ctx, fs.Arg(0), defaultTeam)
		if err != nil {
			return err
		}
		num, err := strconv.Atoi(fs.Arg(1))
		if err != nil {
			return err
		}
		switch sub {
		case "submit":
			tpl, err = c.SubmitTemplateRevision(ctx, tpl.ID, int32(num))
		case "approve":
			tpl, err = c.ApproveTemplateRevision(ctx, tpl.ID, int32(num), *note)
		case "reject":
			tpl, err = c.RejectTemplateRevision(ctx, tpl.ID, int32(num), *note)
		}
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(env.stdout, "Template %s revision %d: %s\n", tpl.Name, num, sub)
		return err

	default:
		return fmt.Errorf("unknown template subcommand %q", sub)
	}
}

func cmdTeam(ctx context.Context, env *cliEnv, args []string) error {
	sub := "ls"
	if len(args) > 0 {
		sub = args[0]
		args = args[1:]
	}
	c, defaultTeam, err := env.apiClient(true)
	if err != nil {
		return err
	}
	switch sub {
	case "ls", "list":
		fs := newFlagSet(env, "idkctl team ls")
		all := fs.Bool("all", false, "All teams (requires team:read)")
		query := fs.String("search", "", "Search query")
		if err := fs.Parse(args); err != nil {
			return err
		}
		page, err := c.ListTeams(ctx, client.ListOptions{Limit: 100, Q: *query, All: *all}, "")
		if err != nil {
			return err
		}
		return env.render(page.Items, func(w *tabwriter.Writer) {
			_, _ = fmt.Fprintln(w, "ID\tNAME\tKIND\tMY ROLE\tMEMBERS")
			for _, t := range page.Items {
				kind := "shared"
				if t.Personal {
					kind = "personal"
				}
				role := "-"
				if t.MyRole != nil {
					role = *t.MyRole
				}
				_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%d\n", t.ID, t.Name, kind, role, t.Members)
			}
		})

	case "get", "quota":
		ref := defaultTeam
		if len(args) > 0 {
			ref = args[0]
		}
		if ref == "" {
			ref = "personal"
		}
		tid, err := c.ResolveTeam(ctx, ref)
		if err != nil {
			return err
		}
		detail, err := c.GetTeam(ctx, tid)
		if err != nil {
			return err
		}
		return env.render(detail, func(w *tabwriter.Writer) {
			_, _ = fmt.Fprintf(w, "TEAM:\t%s (%s)\nCREDIT:\t%.2f (%s / %s)\nWORKSPACES:\t%d / %d\nCPU:\t%dm / %dm\nMEMORY:\t%d MiB / %d MiB\nGPU:\t%d / %d\nSTORAGE:\t%d MiB / %d MiB\n",
				detail.Name, detail.ID, detail.Credit.Balance, detail.Credit.Mode, detail.Credit.State,
				detail.Usage.Used.Workspaces, detail.Usage.Quota.Workspaces,
				detail.Usage.Used.CPUm, detail.Usage.Quota.CPUm,
				detail.Usage.Used.MemoryMB, detail.Usage.Quota.MemoryMB,
				detail.Usage.Used.GPU, detail.Usage.Quota.GPU,
				detail.Usage.Used.StorageMB, detail.Usage.Quota.StorageMB)
		})

	case "create":
		fs := newFlagSet(env, "idkctl team create")
		desc := fs.String("description", "", "Team description")
		if err := fs.Parse(args); err != nil {
			return err
		}
		if fs.NArg() == 0 {
			return errors.New("usage: idkctl team create [--description ...] <name>")
		}
		created, err := c.CreateTeam(ctx, fs.Arg(0), *desc)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(env.stdout, "Created team %s (%s)\n", created.Name, created.ID)
		return err

	case "members":
		ref := defaultTeam
		if len(args) > 0 {
			ref = args[0]
		}
		if ref == "" {
			ref = "personal"
		}
		tid, err := c.ResolveTeam(ctx, ref)
		if err != nil {
			return err
		}
		members, err := c.ListTeamMembers(ctx, tid)
		if err != nil {
			return err
		}
		return env.render(members, func(w *tabwriter.Writer) {
			_, _ = fmt.Fprintln(w, "USERNAME\tROLE\tWORKSPACES\tCPU\tMEMORY")
			for _, m := range members {
				_, _ = fmt.Fprintf(w, "%s\t%s\t%d\t%dm\t%dMi\n",
					m.Username, m.Role, m.Used.Workspaces, m.Used.CPUm, m.Used.MemoryMB)
			}
		})

	case "ledger":
		ref := defaultTeam
		if len(args) > 0 {
			ref = args[0]
		}
		if ref == "" {
			ref = "personal"
		}
		tid, err := c.ResolveTeam(ctx, ref)
		if err != nil {
			return err
		}
		page, err := c.ListTeamLedger(ctx, tid, client.ListOptions{Limit: 50})
		if err != nil {
			return err
		}
		return env.render(page.Items, func(w *tabwriter.Writer) {
			_, _ = fmt.Fprintln(w, "AT\tKIND\tCREDITS\tACTOR\tNOTE")
			for _, e := range page.Items {
				_, _ = fmt.Fprintf(w, "%s\t%s\t%.4f\t%s\t%s\n",
					e.At.Format("2006-01-02 15:04"), e.Kind, e.Credits, e.ActorName, e.Note)
			}
		})

	case "rm", "delete":
		if len(args) == 0 {
			return errors.New("usage: idkctl team rm <team>")
		}
		tid, err := c.ResolveTeam(ctx, args[0])
		if err != nil {
			return err
		}
		return c.DeleteTeam(ctx, tid)

	default:
		return fmt.Errorf("unknown team subcommand %q", sub)
	}
}
