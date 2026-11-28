package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/client"
)

func cmdAdmin(ctx context.Context, env *cliEnv, args []string) error {
	if len(args) == 0 {
		return errors.New("usage: idkctl admin <worker|user|role|permissions|settings|plugin|job|backup|audit|usage>")
	}
	c, _, err := env.apiClient(true)
	if err != nil {
		return err
	}
	domain, rest := args[0], args[1:]
	switch domain {
	case "worker", "workers":
		return adminWorker(ctx, env, c, rest)
	case "user", "users":
		return adminUser(ctx, env, c, rest)
	case "role", "roles":
		roles, err := c.ListRoles(ctx)
		if err != nil {
			return err
		}
		return env.render(roles, func(w *tabwriter.Writer) {
			_, _ = fmt.Fprintln(w, "NAME\tBUILTIN\tHOLDERS\tPERMISSIONS")
			for _, r := range roles {
				_, _ = fmt.Fprintf(w, "%s\t%v\t%d\t%s\n", r.Name, r.Builtin, r.Holders, strings.Join(r.Permissions, ","))
			}
		})
	case "permissions":
		perms, err := c.ListPermissions(ctx)
		if err != nil {
			return err
		}
		return env.render(perms, func(w *tabwriter.Writer) {
			_, _ = fmt.Fprintln(w, "PERMISSION\tDESCRIPTION")
			for _, p := range perms {
				_, _ = fmt.Fprintf(w, "%s\t%s\n", p.Name, p.Description)
			}
		})
	case "settings":
		return adminSettings(ctx, env, c, rest)
	case "plugin", "plugins":
		return adminPlugin(ctx, env, c, rest)
	case "job", "jobs":
		return adminJob(ctx, env, c, rest)
	case "backup", "backups":
		return adminBackup(ctx, env, c, rest)
	case "audit":
		return adminAudit(ctx, env, c, rest)
	case "usage":
		return adminUsage(ctx, env, c, rest)
	default:
		return fmt.Errorf("unknown admin subcommand %q", domain)
	}
}

func adminWorker(ctx context.Context, env *cliEnv, c *client.Client, args []string) error {
	sub := "ls"
	if len(args) > 0 {
		sub = args[0]
		args = args[1:]
	}
	switch sub {
	case "ls", "list":
		workers, err := c.ListWorkers(ctx, "")
		if err != nil {
			return err
		}
		return env.render(workers, func(w *tabwriter.Writer) {
			_, _ = fmt.Fprintln(w, "ID\tNAME\tSTATE\tONLINE\tRUNNING/WS\tVOLUMES\tDOMAIN")
			for _, wk := range workers {
				_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%v\t%d/%d\t%d\t%s\n",
					wk.ID, wk.Name, wk.State, wk.Online, wk.Running, wk.Workspaces, wk.Volumes, wk.Domain)
			}
		})
	case "get":
		if len(args) == 0 {
			return errors.New("usage: idkctl admin worker get <worker>")
		}
		wk, err := c.ResolveWorker(ctx, args[0])
		if err != nil {
			return err
		}
		return env.render(wk, nil)
	case "create", "enroll":
		if len(args) == 0 {
			return errors.New("usage: idkctl admin worker create <name> [title]")
		}
		title := ""
		if len(args) > 1 {
			title = args[1]
		}
		wk, err := c.CreateWorker(ctx, args[0], title)
		if err != nil {
			return err
		}
		return env.render(wk, func(w *tabwriter.Writer) {
			_, _ = fmt.Fprintf(w, "ID:\t%s\nNAME:\t%s\nTOKEN:\t%s\n", wk.ID, wk.Name, wk.Token)
		})
	case "cordon", "uncordon", "maintenance":
		if len(args) == 0 {
			return fmt.Errorf("usage: idkctl admin worker %s <worker>", sub)
		}
		wk, err := c.ResolveWorker(ctx, args[0])
		if err != nil {
			return err
		}
		state := map[string]string{"cordon": "cordoned", "uncordon": "active", "maintenance": "maintenance"}[sub]
		updated, err := c.UpdateWorker(ctx, wk.ID, map[string]any{"state": state})
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(env.stdout, "%s: %s\n", updated.Name, updated.State)
		return err
	case "resume":
		if len(args) == 0 {
			return errors.New("usage: idkctl admin worker resume <worker>")
		}
		wk, err := c.ResolveWorker(ctx, args[0])
		if err != nil {
			return err
		}
		updated, err := c.ResumeWorker(ctx, wk.ID)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(env.stdout, "%s: %s\n", updated.Name, updated.State)
		return err
	case "logs":
		fs := newFlagSet(env, "idkctl admin worker logs")
		limit := fs.Int("limit", 100, "Max log entries")
		instance := fs.String("instance", "", "Agent instance filter")
		if err := fs.Parse(args); err != nil {
			return err
		}
		if fs.NArg() == 0 {
			return errors.New("usage: idkctl admin worker logs <worker>")
		}
		wk, err := c.ResolveWorker(ctx, fs.Arg(0))
		if err != nil {
			return err
		}
		logs, err := c.ListWorkerLogs(ctx, wk.ID, *instance, *limit)
		if err != nil {
			return err
		}
		return env.render(logs, func(w *tabwriter.Writer) {
			_, _ = fmt.Fprintln(w, "AT\tLEVEL\tINSTANCE\tMESSAGE")
			for _, l := range logs {
				_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", l.At.Format("15:04:05"), l.Level, l.Instance, l.Message)
			}
		})
	case "rotate-token":
		fs := newFlagSet(env, "idkctl admin worker rotate-token")
		revoke := fs.Bool("revoke", false, "Disconnect current agents immediately")
		if err := fs.Parse(args); err != nil {
			return err
		}
		if fs.NArg() == 0 {
			return errors.New("usage: idkctl admin worker rotate-token [--revoke] <worker>")
		}
		wk, err := c.ResolveWorker(ctx, fs.Arg(0))
		if err != nil {
			return err
		}
		rotated, err := c.RotateWorkerToken(ctx, wk.ID, *revoke)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(env.stdout, rotated.Token)
		return err
	default:
		return fmt.Errorf("unknown admin worker subcommand %q", sub)
	}
}

func paginateAdminList[T any](limit, offset int, allPages bool, fetch func(opts client.ListOptions) (client.Page[T], error)) ([]T, int64, error) {
	if limit <= 0 {
		limit = 100
	}
	if offset < 0 {
		return nil, 0, errors.New("--offset must be >= 0")
	}
	if !allPages {
		page, err := fetch(client.ListOptions{Limit: limit, Offset: offset})
		return page.Items, page.Total, err
	}
	var all []T
	cur := offset
	var total int64
	for {
		page, err := fetch(client.ListOptions{Limit: limit, Offset: cur})
		if err != nil {
			return nil, 0, err
		}
		total = page.Total
		all = append(all, page.Items...)
		cur += len(page.Items)
		if len(page.Items) == 0 {
			break
		}
		if page.Total > 0 {
			if int64(cur) >= page.Total {
				break
			}
		} else if len(page.Items) < limit {
			break
		}
	}
	return all, total, nil
}

func warnMorePages(env *cliEnv, offset, shown int, total int64) {
	if env.structured() || env.quiet {
		return
	}
	end := int64(offset + shown)
	if total > end {
		_, _ = fmt.Fprintf(env.stderr, "Showing %d-%d of %d (pass --offset %d or --all-pages for more)\n", offset+1, end, total, end)
	}
}

func adminUser(ctx context.Context, env *cliEnv, c *client.Client, args []string) error {
	sub := "ls"
	if len(args) > 0 {
		sub = args[0]
		args = args[1:]
	}
	resolveUser := func(ref string) (client.User, error) {
		if id, err := uuid.Parse(ref); err == nil {
			return c.GetUser(ctx, id)
		}
		users, _, err := paginateAdminList(200, 0, true, func(opts client.ListOptions) (client.Page[client.User], error) {
			opts.Q = ref
			return c.ListUsers(ctx, opts, "", "")
		})
		if err != nil {
			return client.User{}, err
		}
		for _, u := range users {
			if strings.EqualFold(u.Username, ref) {
				return u, nil
			}
		}
		return client.User{}, fmt.Errorf("user %q not found", ref)
	}
	switch sub {
	case "ls", "list":
		fs := newFlagSet(env, "idkctl admin user ls")
		query := fs.String("search", "", "Search query")
		role := fs.String("role", "", "Filter by role")
		status := fs.String("status", "", "Filter by status")
		limit := fs.Int("limit", 100, "Maximum entries per page")
		offset := fs.Int("offset", 0, "Pagination offset")
		allPages := fs.Bool("all-pages", false, "Fetch all pages")
		if err := fs.Parse(args); err != nil {
			return err
		}
		items, total, err := paginateAdminList(*limit, *offset, *allPages, func(opts client.ListOptions) (client.Page[client.User], error) {
			opts.Q = *query
			return c.ListUsers(ctx, opts, *role, *status)
		})
		if err != nil {
			return err
		}
		if err := env.render(items, func(w *tabwriter.Writer) {
			_, _ = fmt.Fprintln(w, "ID\tUSERNAME\tSTATUS\tSOURCE\tROLES")
			for _, u := range items {
				_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n",
					u.ID, u.Username, u.Status, u.Source, strings.Join(u.Roles, ","))
			}
		}); err != nil {
			return err
		}
		if !*allPages {
			warnMorePages(env, *offset, len(items), total)
		}
		return nil
	case "get":
		if len(args) == 0 {
			return errors.New("usage: idkctl admin user get <username-or-id>")
		}
		u, err := resolveUser(args[0])
		if err != nil {
			return err
		}
		return env.render(u, nil)
	case "create":
		fs := newFlagSet(env, "idkctl admin user create")
		password := fs.String("password", "", "Initial password")
		email := fs.String("email", "", "Email address")
		display := fs.String("display-name", "", "Display name")
		rolesRaw := fs.String("roles", "user", "Comma-separated roles")
		if err := fs.Parse(args); err != nil {
			return err
		}
		if fs.NArg() == 0 {
			return errors.New("usage: idkctl admin user create [--password ...] <username>")
		}
		in := client.UserCreate{Username: fs.Arg(0), DisplayName: *display}
		if *password != "" {
			in.Password = password
		}
		if *email != "" {
			in.Email = email
		}
		if *rolesRaw != "" {
			in.Roles = strings.Split(*rolesRaw, ",")
		}
		u, err := c.CreateUser(ctx, in)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(env.stdout, "Created user %s (%s)\n", u.Username, u.ID)
		return err
	case "enable", "disable":
		if len(args) == 0 {
			return fmt.Errorf("usage: idkctl admin user %s <username-or-id>", sub)
		}
		u, err := resolveUser(args[0])
		if err != nil {
			return err
		}
		status := "active"
		if sub == "disable" {
			status = "disabled"
		}
		updated, err := c.UpdateUser(ctx, u.ID, client.UserUpdate{Status: &status})
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(env.stdout, "%s: %s\n", updated.Username, updated.Status)
		return err
	case "rm", "delete":
		if len(args) == 0 {
			return errors.New("usage: idkctl admin user rm <username-or-id>")
		}
		u, err := resolveUser(args[0])
		if err != nil {
			return err
		}
		return c.DeleteUser(ctx, u.ID)
	default:
		return fmt.Errorf("unknown admin user subcommand %q", sub)
	}
}

func adminSettings(ctx context.Context, env *cliEnv, c *client.Client, args []string) error {
	sub := "ls"
	if len(args) > 0 {
		sub = args[0]
		args = args[1:]
	}
	switch sub {
	case "ls", "list":
		sections, err := c.ListSettings(ctx)
		if err != nil {
			return err
		}
		return env.render(sections, func(w *tabwriter.Writer) {
			_, _ = fmt.Fprintln(w, "SECTION\tTITLE\tOVERRIDDEN")
			for _, s := range sections {
				_, _ = fmt.Fprintf(w, "%s\t%s\t%s\n", s.Name, s.Title, strings.Join(s.Overridden, ","))
			}
		})
	case "get":
		if len(args) == 0 {
			return errors.New("usage: idkctl admin settings get <section>")
		}
		sections, err := c.ListSettings(ctx)
		if err != nil {
			return err
		}
		for _, s := range sections {
			if s.Name == args[0] {
				return env.render(s.Value, nil)
			}
		}
		return fmt.Errorf("settings section %q not found", args[0])
	case "set":
		if len(args) < 2 {
			return errors.New("usage: idkctl admin settings set <section> <json-patch-or-key=jsonValue...>")
		}
		patch := map[string]any{}
		if len(args) == 2 && strings.HasPrefix(strings.TrimSpace(args[1]), "{") {
			if err := json.Unmarshal([]byte(args[1]), &patch); err != nil {
				return err
			}
		} else {
			for _, kv := range args[1:] {
				k, rawVal, ok := strings.Cut(kv, "=")
				if !ok {
					return fmt.Errorf("expected key=value, got %q", kv)
				}
				var parsed any
				if err := json.Unmarshal([]byte(rawVal), &parsed); err != nil {
					parsed = rawVal
				}
				patch[k] = parsed
			}
		}
		updated, err := c.UpdateSettings(ctx, args[0], patch)
		if err != nil {
			return err
		}
		return env.render(updated.Value, nil)
	default:
		return fmt.Errorf("unknown admin settings subcommand %q", sub)
	}
}

func adminPlugin(ctx context.Context, env *cliEnv, c *client.Client, args []string) error {
	sub := "ls"
	if len(args) > 0 {
		sub = args[0]
		args = args[1:]
	}
	switch sub {
	case "ls", "list":
		plugins, err := c.ListPlugins(ctx)
		if err != nil {
			return err
		}
		return env.render(plugins, func(w *tabwriter.Writer) {
			_, _ = fmt.Fprintln(w, "NAME\tTITLE\tENABLED\tACTIVE\tREQUIRES")
			for _, p := range plugins {
				_, _ = fmt.Fprintf(w, "%s\t%s\t%v\t%v\t%s\n",
					p.Name, p.Title, p.Enabled, p.Active, strings.Join(p.Requires, ","))
			}
		})
	case "enable", "disable":
		if len(args) == 0 {
			return fmt.Errorf("usage: idkctl admin plugin %s <name>", sub)
		}
		p, err := c.SetPluginEnabled(ctx, args[0], sub == "enable")
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(env.stdout, "%s: enabled=%v active=%v\n", p.Name, p.Enabled, p.Active)
		return err
	default:
		return fmt.Errorf("unknown admin plugin subcommand %q", sub)
	}
}

func adminJob(ctx context.Context, env *cliEnv, c *client.Client, args []string) error {
	sub := "ls"
	if len(args) > 0 {
		sub = args[0]
		args = args[1:]
	}
	switch sub {
	case "ls", "list":
		fs := newFlagSet(env, "idkctl admin job ls")
		status := fs.String("status", "", "Status filter")
		kind := fs.String("kind", "", "Job kind filter")
		limit := fs.Int("limit", 100, "Maximum entries per page")
		offset := fs.Int("offset", 0, "Pagination offset")
		allPages := fs.Bool("all-pages", false, "Fetch all pages")
		if err := fs.Parse(args); err != nil {
			return err
		}
		items, total, err := paginateAdminList(*limit, *offset, *allPages, func(opts client.ListOptions) (client.Page[client.Job], error) {
			return c.ListJobs(ctx, opts, *status, *kind)
		})
		if err != nil {
			return err
		}
		if err := env.render(items, func(w *tabwriter.Writer) {
			_, _ = fmt.Fprintln(w, "ID\tKIND\tSTATUS\tATTEMPTS\tERROR")
			for _, j := range items {
				_, _ = fmt.Fprintf(w, "%d\t%s\t%s\t%d/%d\t%s\n",
					j.ID, j.Kind, j.Status, j.Attempts, j.MaxAttempts, j.Error)
			}
		}); err != nil {
			return err
		}
		if !*allPages {
			warnMorePages(env, *offset, len(items), total)
		}
		return nil
	case "get":
		if len(args) == 0 {
			return errors.New("usage: idkctl admin job get <id>")
		}
		id, err := strconv.ParseInt(args[0], 10, 64)
		if err != nil {
			return err
		}
		job, err := c.GetJob(ctx, id)
		if err != nil {
			return err
		}
		return env.render(job, nil)
	case "kinds":
		kinds, err := c.ListJobKinds(ctx)
		if err != nil {
			return err
		}
		return env.render(kinds, func(w *tabwriter.Writer) {
			_, _ = fmt.Fprintln(w, "KIND\tMANUAL\tINTERVAL\tENABLED")
			for _, k := range kinds {
				iv, en := "-", "-"
				if k.Schedule != nil {
					iv = fmt.Sprintf("%ds", k.Schedule.IntervalS)
					en = fmt.Sprint(k.Schedule.Enabled)
				}
				_, _ = fmt.Fprintf(w, "%s\t%v\t%s\t%s\n", k.Name, k.Manual, iv, en)
			}
		})
	case "run":
		if len(args) == 0 {
			return errors.New("usage: idkctl admin job run <kind>")
		}
		job, err := c.RunJobKind(ctx, args[0])
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(env.stdout, "Job %d (%s): %s\n", job.ID, job.Kind, job.Status)
		return err
	case "retry", "cancel":
		if len(args) == 0 {
			return fmt.Errorf("usage: idkctl admin job %s <id>", sub)
		}
		id, err := strconv.ParseInt(args[0], 10, 64)
		if err != nil {
			return err
		}
		var job client.Job
		if sub == "retry" {
			job, err = c.RetryJob(ctx, id)
		} else {
			job, err = c.CancelJob(ctx, id)
		}
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(env.stdout, "Job %d: %s\n", job.ID, job.Status)
		return err
	default:
		return fmt.Errorf("unknown admin job subcommand %q", sub)
	}
}

func adminBackup(ctx context.Context, env *cliEnv, c *client.Client, args []string) error {
	sub := "ls"
	if len(args) > 0 {
		sub = args[0]
		args = args[1:]
	}
	switch sub {
	case "ls", "list":
		fs := newFlagSet(env, "idkctl admin backup ls")
		limit := fs.Int("limit", 50, "Maximum entries per page")
		offset := fs.Int("offset", 0, "Pagination offset")
		allPages := fs.Bool("all-pages", false, "Fetch all pages")
		if err := fs.Parse(args); err != nil {
			return err
		}
		items, total, err := paginateAdminList(*limit, *offset, *allPages, func(opts client.ListOptions) (client.Page[client.Backup], error) {
			return c.ListBackups(ctx, opts)
		})
		if err != nil {
			return err
		}
		if err := env.render(items, func(w *tabwriter.Writer) {
			_, _ = fmt.Fprintln(w, "ID\tSTATUS\tSIZE\tSTARTED\tKEY")
			for _, b := range items {
				_, _ = fmt.Fprintf(w, "%d\t%s\t%d B\t%s\t%s\n",
					b.ID, b.Status, b.SizeBytes, b.StartedAt.Format("2006-01-02 15:04"), b.Key)
			}
		}); err != nil {
			return err
		}
		if !*allPages {
			warnMorePages(env, *offset, len(items), total)
		}
		return nil
	case "create", "take":
		job, err := c.TakeBackup(ctx)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(env.stdout, "Enqueued backup job %d (%s)\n", job.ID, job.Status)
		return err
	case "download":
		if len(args) == 0 {
			return errors.New("usage: idkctl admin backup download <backup-id>")
		}
		id, err := strconv.ParseInt(args[0], 10, 64)
		if err != nil {
			return err
		}
		dlURL, err := c.DownloadBackupURL(ctx, id)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(env.stdout, dlURL)
		return err
	default:
		return fmt.Errorf("unknown admin backup subcommand %q", sub)
	}
}

func adminAudit(ctx context.Context, env *cliEnv, c *client.Client, args []string) error {
	sub := "ls"
	if len(args) > 0 && (args[0] == "ls" || args[0] == "list" || args[0] == "export") {
		sub = args[0]
		args = args[1:]
	}
	fs := newFlagSet(env, "idkctl admin audit "+sub)
	action := fs.String("action", "", "Filter by audit action")
	query := fs.String("search", "", "Search actor or target")
	limit := fs.Int("limit", 100, "Max entries per page")
	offset := fs.Int("offset", 0, "Pagination offset")
	allPages := fs.Bool("all-pages", false, "Fetch all pages")
	outFile := fs.String("file", "-", "Output file for export")
	if err := fs.Parse(args); err != nil {
		return err
	}
	opts := client.AuditListOptions{
		ListOptions: client.ListOptions{Limit: *limit, Offset: *offset, Q: *query},
		Action:      *action,
	}
	if sub == "export" {
		if *outFile != "-" {
			f, err := os.Create(*outFile)
			if err != nil {
				return err
			}
			defer func() { _ = f.Close() }()
			return c.ExportAuditLogs(ctx, opts, f)
		}
		return c.ExportAuditLogs(ctx, opts, env.stdout)
	}
	items, total, err := paginateAdminList(*limit, *offset, *allPages, func(lo client.ListOptions) (client.Page[client.AuditLog], error) {
		lo.Q = *query
		return c.ListAuditLogs(ctx, client.AuditListOptions{ListOptions: lo, Action: *action})
	})
	if err != nil {
		return err
	}
	if err := env.render(items, func(w *tabwriter.Writer) {
		_, _ = fmt.Fprintln(w, "AT\tACTOR\tACTION\tTARGET\tIP")
		for _, a := range items {
			_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n",
				a.At.Format("2006-01-02 15:04:05"), a.ActorName, a.Action, a.Target, a.IP)
		}
	}); err != nil {
		return err
	}
	if !*allPages {
		warnMorePages(env, *offset, len(items), total)
	}
	return nil
}

func adminUsage(ctx context.Context, env *cliEnv, c *client.Client, args []string) error {
	sub := "nodes"
	if len(args) > 0 {
		sub = args[0]
	}
	switch sub {
	case "nodes":
		nodes, err := c.ListNodeUsage(ctx)
		if err != nil {
			return err
		}
		return env.render(nodes, func(w *tabwriter.Writer) {
			_, _ = fmt.Fprintln(w, "WORKER\tNODE\tCPU\tMEMORY")
			for _, n := range nodes {
				_, _ = fmt.Fprintf(w, "%s\t%s\t%dm / %dm\t%dMi / %dMi\n",
					n.Worker, n.Name, n.CPUm, n.AllocatableCPUm, n.MemoryMB, n.AllocatableMemoryMB)
			}
		})
	case "workspaces":
		ws, err := c.ListTopWorkspaces(ctx, "cpu", 50)
		if err != nil {
			return err
		}
		return env.render(ws, func(w *tabwriter.Writer) {
			_, _ = fmt.Fprintln(w, "ID\tNAME\tTEAM\tWORKER\tCPU\tMEMORY")
			for _, item := range ws {
				_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%dm/%dm\t%dMi/%dMi\n",
					item.ID, item.Name, item.TeamName, item.Worker, item.CPUm, item.LimitCPUm, item.MemoryMB, item.LimitMemoryMB)
			}
		})
	case "volumes":
		vols, err := c.ListTopVolumes(ctx, 50)
		if err != nil {
			return err
		}
		return env.render(vols, func(w *tabwriter.Writer) {
			_, _ = fmt.Fprintln(w, "ID\tNAME\tTEAM\tWORKER\tUSED / CAPACITY")
			for _, v := range vols {
				_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%dMi / %dMi\n",
					v.ID, v.Name, v.TeamName, v.Worker, v.UsedMB, v.CapacityMB)
			}
		})
	default:
		return fmt.Errorf("unknown admin usage subcommand %q (want nodes, workspaces, volumes)", sub)
	}
}

func cmdCompletion(env *cliEnv, args []string) error {
	shell := "bash"
	if len(args) > 0 {
		shell = args[0]
	}
	const cmds = "login logout whoami context token ssh-key ws ssh config-ssh port-forward ls cp mkdir rm-file tasks var vol cluster template team admin mcp completion version"
	switch shell {
	case "bash":
		_, err := fmt.Fprintf(env.stdout, "complete -W %q idkctl\n", cmds)
		return err
	case "zsh":
		_, err := fmt.Fprintf(env.stdout, "#compdef idkctl\n_idkctl() { local -a commands=(%s); _describe 'command' commands; }\ncompdef _idkctl idkctl\n", cmds)
		return err
	case "fish":
		for c := range strings.SplitSeq(cmds, " ") {
			_, _ = fmt.Fprintf(env.stdout, "complete -c idkctl -f -n '__fish_use_subcommand' -a %s\n", c)
		}
		return nil
	default:
		return fmt.Errorf("unsupported shell %q (want bash, zsh, fish)", shell)
	}
}
