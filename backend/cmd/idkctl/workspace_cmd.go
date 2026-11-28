package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/client"
)

type stringSliceFlag []string

func (s *stringSliceFlag) String() string { return strings.Join(*s, ",") }
func (s *stringSliceFlag) Set(v string) error {
	*s = append(*s, v)
	return nil
}

func parseMountSpec(c *client.Client, ctx context.Context, spec, defaultTeam string) (client.Mount, error) {
	parts := strings.Split(spec, ":")
	if len(parts) < 2 || len(parts) > 3 {
		return client.Mount{}, fmt.Errorf("invalid mount %q (expected volume:/mount/path[:ro])", spec)
	}
	ro := false
	if len(parts) == 3 {
		if parts[2] != "ro" {
			return client.Mount{}, fmt.Errorf("invalid mount option %q in %q (only \"ro\" is supported)", parts[2], spec)
		}
		ro = true
	}
	if strings.TrimSpace(parts[0]) == "" || !strings.HasPrefix(parts[1], "/") {
		return client.Mount{}, fmt.Errorf("invalid mount %q (expected volume:/mount/path[:ro])", spec)
	}
	vol, err := c.ResolveVolume(ctx, parts[0], defaultTeam)
	if err != nil {
		return client.Mount{}, err
	}
	return client.Mount{VolumeID: vol.ID, MountPath: parts[1], ReadOnly: ro}, nil
}

func cmdWorkspace(ctx context.Context, env *cliEnv, args []string) error {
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
		fs := newFlagSet(env, "idkctl ws ls")
		phase := fs.String("phase", "", "Filter by phase (running, stopped, starting, failed)")
		query := fs.String("search", "", "Search query")
		all := fs.Bool("all", false, "List across all teams (requires workspace:read)")
		limit := fs.Int("limit", 100, "Maximum items")
		if err := fs.Parse(args); err != nil {
			return err
		}
		var teamID *uuid.UUID
		if defaultTeam != "" && !*all {
			id, err := c.ResolveTeam(ctx, defaultTeam)
			if err != nil {
				return err
			}
			teamID = &id
		}
		page, err := c.ListWorkspaces(ctx, client.WorkspaceListOptions{
			ListOptions: client.ListOptions{Limit: *limit, Q: *query, All: *all},
			Phase:       *phase,
			TeamID:      teamID,
		})
		if err != nil {
			return err
		}
		if env.quiet {
			for _, ws := range page.Items {
				_, _ = fmt.Fprintln(env.stdout, ws.ID)
			}
			return nil
		}
		return env.render(page.Items, func(w *tabwriter.Writer) {
			_, _ = fmt.Fprintln(w, "ID\tNAME\tTEAM\tPHASE\tCPU\tMEMORY\tGPU\tWORKER")
			for _, ws := range page.Items {
				gpu := "-"
				if ws.GPU > 0 {
					gpu = fmt.Sprintf("%d %s", ws.GPU, ws.Accelerator)
				}
				_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%dm\t%dMi\t%s\t%s\n",
					ws.ID, ws.Name, ws.TeamName, ws.Phase, ws.CPUm, ws.MemoryMB, strings.TrimSpace(gpu), ws.Worker.Name)
			}
		})

	case "get", "inspect":
		ref, err := env.defaultWorkspace(args)
		if err != nil {
			return err
		}
		ws, err := c.ResolveWorkspace(ctx, ref, defaultTeam)
		if err != nil {
			return err
		}
		if env.quiet {
			_, err = fmt.Fprintln(env.stdout, ws.ID)
			return err
		}
		return env.render(ws, func(w *tabwriter.Writer) {
			_, _ = fmt.Fprintf(w, "ID:\t%s\nNAME:\t%s\nTEAM:\t%s (%s)\nPHASE:\t%s (desired: %s)\nIMAGE:\t%s\nRESOURCES:\t%dm CPU, %d MiB RAM, %d GPU (%s)\nWORKER:\t%s (online=%v)\n",
				ws.ID, ws.Name, ws.TeamName, ws.TeamID, ws.Phase, ws.Desired, ws.Image, ws.CPUm, ws.MemoryMB, ws.GPU, ws.Accelerator, ws.Worker.Name, ws.Worker.Online)
			if ws.URL != nil {
				_, _ = fmt.Fprintf(w, "URL:\t%s\n", *ws.URL)
			}
			if ws.StatusMessage != "" {
				_, _ = fmt.Fprintf(w, "STATUS:\t%s %s\n", ws.StatusCode, ws.StatusMessage)
			}
		})

	case "create", "new":
		fs := newFlagSet(env, "idkctl ws create")
		tplRef := fs.String("template", "", "Template UUID or name (required)")
		desc := fs.String("description", "", "Description")
		cpu := fs.Int64("cpu", 0, "CPU in millicores")
		mem := fs.Int64("memory", 0, "Memory in MiB")
		gpu := fs.Int64("gpu", -1, "Number of GPUs/NPUs")
		accel := fs.String("accelerator", "", "Accelerator class")
		shm := fs.Int64("shm", -1, "Size of /dev/shm in MiB")
		storage := fs.Int64("storage", 0, "Home volume size in MiB")
		volClass := fs.String("volume-class", "", "Home volume storage class")
		workerRef := fs.String("worker", "", "Target worker name or UUID")
		idle := fs.Int64("idle-timeout", -1, "Idle timeout in seconds (0 disables)")
		noStart := fs.Bool("no-start", false, "Create stopped without starting")
		wait := fs.Bool("wait", false, "Wait until running")
		waitTimeout := fs.Duration("timeout", 5*time.Minute, "Wait timeout")
		var mountFlags stringSliceFlag
		fs.Var(&mountFlags, "mount", "Volume mount spec volume:/path[:ro] (repeatable)")
		if err := fs.Parse(args); err != nil {
			return err
		}
		if fs.NArg() == 0 || *tplRef == "" {
			return errors.New("usage: idkctl ws create --template <template> [flags] <name>")
		}
		tpl, err := c.ResolveTemplate(ctx, *tplRef, defaultTeam)
		if err != nil {
			return err
		}
		in := client.WorkspaceCreate{
			Name:        fs.Arg(0),
			Description: *desc,
			TemplateID:  tpl.ID,
			Accelerator: *accel,
			VolumeClass: *volClass,
		}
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
		if *shm >= 0 {
			in.ShmMB = shm
		}
		if *storage > 0 {
			in.StorageMB = storage
		}
		if *idle >= 0 {
			in.IdleTimeoutS = idle
		}
		if *noStart {
			start := false
			in.Start = &start
		}
		if *workerRef != "" {
			wid, err := c.ResolveLocation(ctx, *workerRef)
			if err != nil {
				return err
			}
			in.WorkerID = &wid
		}
		for _, spec := range mountFlags {
			m, err := parseMountSpec(c, ctx, spec, defaultTeam)
			if err != nil {
				return err
			}
			in.Volumes = append(in.Volumes, m)
		}
		ws, err := c.CreateWorkspace(ctx, in)
		if err != nil {
			return err
		}
		if *wait && !*noStart {
			wctx, cancel := context.WithTimeout(ctx, *waitTimeout)
			defer cancel()
			ws, err = c.WaitWorkspace(wctx, ws.ID, "running")
			if err != nil {
				return err
			}
		}
		if env.quiet {
			_, err = fmt.Fprintln(env.stdout, ws.ID)
			return err
		}
		return env.render(ws, func(w *tabwriter.Writer) {
			_, _ = fmt.Fprintf(w, "Created workspace %s (%s) — phase: %s\n", ws.Name, ws.ID, ws.Phase)
		})

	case "edit", "update":
		fs := newFlagSet(env, "idkctl ws edit")
		name := fs.String("name", "", "New name")
		desc := fs.String("description", "", "New description")
		cpu := fs.Int64("cpu", 0, "CPU in millicores")
		mem := fs.Int64("memory", 0, "Memory in MiB")
		gpu := fs.Int64("gpu", -1, "Number of GPUs")
		accel := fs.String("accelerator", "", "Accelerator class")
		idle := fs.Int64("idle-timeout", -1, "Idle timeout in seconds")
		if err := fs.Parse(args); err != nil {
			return err
		}
		ref, err := env.defaultWorkspace(fs.Args())
		if err != nil {
			return err
		}
		ws, err := c.ResolveWorkspace(ctx, ref, defaultTeam)
		if err != nil {
			return err
		}
		var patch client.WorkspaceUpdate
		if *name != "" {
			patch.Name = name
		}
		if *desc != "" {
			patch.Description = desc
		}
		if *cpu > 0 {
			patch.CPUm = cpu
		}
		if *mem > 0 {
			patch.MemoryMB = mem
		}
		if *gpu >= 0 {
			patch.GPU = gpu
		}
		if *accel != "" {
			patch.Accelerator = accel
		}
		if *idle >= 0 {
			patch.IdleTimeoutS = idle
		}
		updated, err := c.UpdateWorkspace(ctx, ws.ID, patch)
		if err != nil {
			return err
		}
		return env.render(updated, func(w *tabwriter.Writer) {
			_, _ = fmt.Fprintf(w, "Updated workspace %s (%s)\n", updated.Name, updated.ID)
		})

	case "start", "stop":
		fs := newFlagSet(env, "idkctl ws "+sub)
		wait := fs.Bool("wait", false, "Wait for convergence")
		timeout := fs.Duration("timeout", 5*time.Minute, "Wait timeout")
		if err := fs.Parse(args); err != nil {
			return err
		}
		if fs.NArg() == 0 {
			return fmt.Errorf("usage: idkctl ws %s [--wait] <workspace...>", sub)
		}
		for _, ref := range fs.Args() {
			ws, err := c.ResolveWorkspace(ctx, ref, defaultTeam)
			if err != nil {
				return err
			}
			if sub == "start" {
				ws, err = c.StartWorkspace(ctx, ws.ID)
			} else {
				ws, err = c.StopWorkspace(ctx, ws.ID)
			}
			if err != nil {
				return err
			}
			if *wait {
				wctx, cancel := context.WithTimeout(ctx, *timeout)
				target := "running"
				if sub == "stop" {
					target = "stopped"
				}
				ws, err = c.WaitWorkspace(wctx, ws.ID, target)
				cancel()
				if err != nil {
					return err
				}
			}
			if env.quiet {
				_, _ = fmt.Fprintln(env.stdout, ws.ID)
			} else {
				_, _ = fmt.Fprintf(env.stdout, "%s: %s\n", ws.Name, ws.Phase)
			}
		}
		return nil

	case "restart":
		fs := newFlagSet(env, "idkctl ws restart")
		timeout := fs.Duration("timeout", 5*time.Minute, "Restart timeout")
		if err := fs.Parse(args); err != nil {
			return err
		}
		ref, err := env.defaultWorkspace(fs.Args())
		if err != nil {
			return err
		}
		ws, err := c.ResolveWorkspace(ctx, ref, defaultTeam)
		if err != nil {
			return err
		}
		wctx, cancel := context.WithTimeout(ctx, *timeout)
		defer cancel()
		if ws.Phase != "stopped" {
			if _, err := c.StopWorkspace(wctx, ws.ID); err != nil {
				return err
			}
			if _, err := c.WaitWorkspace(wctx, ws.ID, "stopped"); err != nil {
				return err
			}
		}
		if _, err := c.StartWorkspace(wctx, ws.ID); err != nil {
			return err
		}
		ws, err = c.WaitWorkspace(wctx, ws.ID, "running")
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(env.stdout, "%s: %s\n", ws.Name, ws.Phase)
		return err

	case "rm", "delete":
		if len(args) == 0 {
			return errors.New("usage: idkctl ws rm <workspace...>")
		}
		for _, ref := range args {
			ws, err := c.ResolveWorkspace(ctx, ref, defaultTeam)
			if err != nil {
				return err
			}
			if err := c.DeleteWorkspace(ctx, ws.ID); err != nil {
				return err
			}
			if env.quiet {
				_, _ = fmt.Fprintln(env.stdout, ws.ID)
			} else {
				_, _ = fmt.Fprintf(env.stdout, "Deleted %s (%s)\n", ws.Name, ws.ID)
			}
		}
		return nil

	case "wait":
		fs := newFlagSet(env, "idkctl ws wait")
		phase := fs.String("phase", "running", "Target phase")
		timeout := fs.Duration("timeout", 5*time.Minute, "Timeout")
		if err := fs.Parse(args); err != nil {
			return err
		}
		ref, err := env.defaultWorkspace(fs.Args())
		if err != nil {
			return err
		}
		ws, err := c.ResolveWorkspace(ctx, ref, defaultTeam)
		if err != nil {
			return err
		}
		wctx, cancel := context.WithTimeout(ctx, *timeout)
		defer cancel()
		ws, err = c.WaitWorkspace(wctx, ws.ID, *phase)
		if err != nil {
			return err
		}
		return env.render(ws, func(w *tabwriter.Writer) {
			_, _ = fmt.Fprintf(w, "%s: %s\n", ws.Name, ws.Phase)
		})

	case "open":
		fs := newFlagSet(env, "idkctl ws open")
		targetPath := fs.String("path", "/", "Path inside the workspace to open")
		noBrowser := fs.Bool("no-browser", false, "Print signed URL without launching browser")
		if err := fs.Parse(args); err != nil {
			return err
		}
		ref, err := env.defaultWorkspace(fs.Args())
		if err != nil {
			return err
		}
		ws, err := c.ResolveWorkspace(ctx, ref, defaultTeam)
		if err != nil {
			return err
		}
		session, err := c.OpenWorkspace(ctx, ws.ID, *targetPath)
		if err != nil {
			return err
		}
		targetURL, err := validateBrowserURL(session.URL)
		if err != nil {
			return fmt.Errorf("server returned unsafe workspace URL: %w", err)
		}
		if !*noBrowser {
			_ = openBrowser(ctx, targetURL)
		}
		_, err = fmt.Fprintln(env.stdout, targetURL)
		return err

	case "usage":
		ref, err := env.defaultWorkspace(args)
		if err != nil {
			return err
		}
		ws, err := c.ResolveWorkspace(ctx, ref, defaultTeam)
		if err != nil {
			return err
		}
		used, err := c.GetWorkspaceUsage(ctx, ws.ID)
		if err != nil {
			return err
		}
		return env.render(used, func(w *tabwriter.Writer) {
			_, _ = fmt.Fprintf(w, "MEASURED:\t%v\nCPU:\t%dm\nMEMORY:\t%d MiB\nRX:\t%d B/s\nTX:\t%d B/s\n",
				used.Measured, used.CPUm, used.MemoryMB, used.RxBps, used.TxBps)
		})

	default:
		return fmt.Errorf("unknown workspace subcommand %q", sub)
	}
}
