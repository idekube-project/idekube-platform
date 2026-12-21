package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"text/tabwriter"

	"github.com/idekube-project/idekube-platform/backend/client"
)

func parseRemotePath(spec string) (wsRef, remotePath string, isRemote bool) {
	// Guard Windows drive letters like C:\foo from being mistaken for ws:path.
	if len(spec) >= 2 && spec[1] == ':' && (strings.Contains(spec, `\`) || len(spec) == 2) {
		return "", spec, false
	}
	if ws, p, ok := strings.Cut(spec, ":"); ok && ws != "" && strings.HasPrefix(p, "/") {
		return stripSSHPrefix(ws), p, true
	}
	return "", spec, false
}

func cmdFilesLS(ctx context.Context, env *cliEnv, args []string) error {
	if len(args) == 0 {
		return errors.New("usage: idkctl ls <workspace>[:/path]")
	}
	c, defaultTeam, err := env.apiClient(true)
	if err != nil {
		return err
	}
	wsPart, dirPath, ok := strings.Cut(args[0], ":")
	if !ok {
		dirPath = "/"
	}
	ws, err := c.ResolveWorkspace(ctx, stripSSHPrefix(wsPart), defaultTeam)
	if err != nil {
		return err
	}
	listing, err := c.Sidecar(ws.ID).ListFiles(ctx, dirPath)
	if err != nil {
		return err
	}
	return env.render(listing, func(w *tabwriter.Writer) {
		_, _ = fmt.Fprintln(w, "TYPE\tSIZE\tMODIFIED\tPATH")
		for _, e := range listing.Entries {
			if e.Error != "" {
				_, _ = fmt.Fprintf(w, "error\t-\t-\t%s (%s)\n", e.Path, e.Error)
				continue
			}
			kind := "file"
			if e.Dir {
				kind = "dir"
			}
			_, _ = fmt.Fprintf(w, "%s\t%d\t%s\t%s\n", kind, e.Size, e.Modified.Format("2006-01-02 15:04"), e.Path)
		}
	})
}

func cmdFilesCP(ctx context.Context, env *cliEnv, args []string) error {
	fs := newFlagSet(env, "idkctl cp")
	overwrite := fs.Bool("overwrite", false, "Overwrite destination file if it exists")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 2 {
		return errors.New("usage: idkctl cp [--overwrite] <ws:/remote/path | local/path> <local/path | ws:/remote/path>")
	}
	src, dst := fs.Arg(0), fs.Arg(1)
	srcWS, srcRemote, srcIsRemote := parseRemotePath(src)
	dstWS, dstRemote, dstIsRemote := parseRemotePath(dst)
	if srcIsRemote == dstIsRemote {
		return errors.New("exactly one of source or destination must be a workspace path (workspace:/absolute/path)")
	}

	c, defaultTeam, err := env.apiClient(true)
	if err != nil {
		return err
	}

	if srcIsRemote {
		ws, err := c.ResolveWorkspace(ctx, srcWS, defaultTeam)
		if err != nil {
			return err
		}
		body, ct, err := c.Sidecar(ws.ID).OpenDownload(ctx, srcRemote)
		if err != nil {
			return err
		}
		defer func() { _ = body.Close() }()

		outPath := dst
		if info, statErr := os.Stat(dst); statErr == nil && info.IsDir() {
			outPath = filepath.Join(dst, path.Base(srcRemote))
		}
		if ct == "application/zip" && !strings.HasSuffix(outPath, ".zip") {
			outPath += ".zip"
		}
		if !*overwrite {
			if _, statErr := os.Stat(outPath); statErr == nil {
				return fmt.Errorf("%s already exists (pass --overwrite to replace)", outPath)
			}
		}
		if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
			return err
		}
		tmpFile, err := os.CreateTemp(filepath.Dir(outPath), ".idkctl-cp-*")
		if err != nil {
			return err
		}
		tmpName := tmpFile.Name()
		defer func() {
			if tmpName != "" {
				_ = os.Remove(tmpName)
			}
		}()
		_, copyErr := io.Copy(tmpFile, body)
		closeErr := tmpFile.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
		if err := publishDownloadedFile(tmpName, outPath, *overwrite, os.Link); err != nil {
			return err
		}
		tmpName = ""
		_, err = fmt.Fprintf(env.stdout, "Downloaded %s:%s -> %s\n", ws.Name, srcRemote, outPath)
		return err
	}

	ws, err := c.ResolveWorkspace(ctx, dstWS, defaultTeam)
	if err != nil {
		return err
	}
	inFile, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = inFile.Close() }()
	info, err := inFile.Stat()
	if err != nil {
		return err
	}
	if info.IsDir() {
		return errors.New("uploading a directory directly is not supported; archive it or use 'idkctl config-ssh' with scp -r")
	}
	if strings.HasSuffix(dstRemote, "/") {
		dstRemote = path.Join(dstRemote, filepath.Base(src))
	}
	if err := c.Sidecar(ws.ID).Upload(ctx, dstRemote, inFile, *overwrite); err != nil {
		return err
	}
	_, err = fmt.Fprintf(env.stdout, "Uploaded %s -> %s:%s\n", src, ws.Name, dstRemote)
	return err
}

func publishDownloadedFile(tmpPath, outPath string, overwrite bool, linkFn func(string, string) error) error {
	if overwrite {
		return os.Rename(tmpPath, outPath)
	}
	if err := linkFn(tmpPath, outPath); err == nil {
		_ = os.Remove(tmpPath)
		return nil
	} else if errors.Is(err, os.ErrExist) {
		return fmt.Errorf("%s already exists (pass --overwrite to replace)", outPath)
	}
	// Filesystems without hard links (e.g. FAT/FUSE): fall back to atomic O_CREAT|O_EXCL.
	dst, err := os.OpenFile(outPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return fmt.Errorf("%s already exists (pass --overwrite to replace)", outPath)
		}
		return err
	}
	src, err := os.Open(tmpPath)
	if err != nil {
		_ = dst.Close()
		_ = os.Remove(outPath)
		return err
	}
	_, copyErr := io.Copy(dst, src)
	srcCloseErr := src.Close()
	dstCloseErr := dst.Close()
	if copyErr != nil || srcCloseErr != nil || dstCloseErr != nil {
		_ = os.Remove(outPath)
		return errors.Join(copyErr, srcCloseErr, dstCloseErr)
	}
	_ = os.Remove(tmpPath)
	return nil
}

func cmdFilesMkdir(ctx context.Context, env *cliEnv, args []string) error {
	if len(args) != 1 {
		return errors.New("usage: idkctl mkdir <workspace>:/absolute/path")
	}
	wsRef, remotePath, ok := parseRemotePath(args[0])
	if !ok {
		return errors.New("expected <workspace>:/absolute/path")
	}
	c, defaultTeam, err := env.apiClient(true)
	if err != nil {
		return err
	}
	ws, err := c.ResolveWorkspace(ctx, wsRef, defaultTeam)
	if err != nil {
		return err
	}
	return c.Sidecar(ws.ID).CreateFolder(ctx, remotePath)
}

func cmdFilesRM(ctx context.Context, env *cliEnv, args []string) error {
	if len(args) != 1 {
		return errors.New("usage: idkctl rm-file <workspace>:/absolute/path")
	}
	wsRef, remotePath, ok := parseRemotePath(args[0])
	if !ok {
		return errors.New("expected <workspace>:/absolute/path")
	}
	c, defaultTeam, err := env.apiClient(true)
	if err != nil {
		return err
	}
	ws, err := c.ResolveWorkspace(ctx, wsRef, defaultTeam)
	if err != nil {
		return err
	}
	return c.Sidecar(ws.ID).DeleteFile(ctx, remotePath)
}

func cmdTasks(ctx context.Context, env *cliEnv, args []string) error {
	fs := newFlagSet(env, "idkctl tasks")
	tailBytes := fs.Int64("tail", 0, "Tail bytes when inspecting a single task log (0 = all retained)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	ref, err := env.defaultWorkspace(fs.Args())
	if err != nil {
		return err
	}
	c, defaultTeam, err := env.apiClient(true)
	if err != nil {
		return err
	}
	ws, err := c.ResolveWorkspace(ctx, ref, defaultTeam)
	if err != nil {
		return err
	}
	sc := c.Sidecar(ws.ID)
	if fs.NArg() >= 2 {
		logOut, err := sc.GetTaskLog(ctx, fs.Arg(1), *tailBytes)
		if err != nil {
			return err
		}
		if env.structured() {
			return env.render(logOut, nil)
		}
		_, err = fmt.Fprint(env.stdout, logOut.Log)
		return err
	}
	tasks, err := sc.ListTasks(ctx)
	if err != nil {
		return err
	}
	return env.render(tasks, func(w *tabwriter.Writer) {
		_, _ = fmt.Fprintln(w, "NAME\tSTATE\tEXIT CODE")
		for _, t := range tasks {
			code := "-"
			if t.ExitCode != nil {
				code = fmt.Sprint(*t.ExitCode)
			}
			_, _ = fmt.Fprintf(w, "%s\t%s\t%s\n", t.Name, t.State, code)
		}
	})
}

func cmdVar(ctx context.Context, env *cliEnv, args []string) error {
	sub := "ls"
	if len(args) > 0 {
		sub = args[0]
		args = args[1:]
	}
	fs := newFlagSet(env, "idkctl var "+sub)
	wsRef := fs.String("workspace", "", "Target workspace (defaults to profile variables)")
	clRef := fs.String("cluster", "", "Target cluster")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *wsRef != "" && *clRef != "" {
		return errors.New("specify at most one of --workspace or --cluster")
	}

	c, defaultTeam, err := env.apiClient(true)
	if err != nil {
		return err
	}
	var wsID, clID string
	if *wsRef != "" {
		ws, err := c.ResolveWorkspace(ctx, *wsRef, defaultTeam)
		if err != nil {
			return err
		}
		wsID = ws.ID
	}
	if *clRef != "" {
		cl, err := c.ResolveCluster(ctx, *clRef, defaultTeam)
		if err != nil {
			return err
		}
		clID = cl.ID
	}

	listVars := func() ([]client.Variable, error) {
		switch {
		case wsID != "":
			return c.ListWorkspaceVariables(ctx, wsID)
		case clID != "":
			return c.ListClusterVariables(ctx, clID)
		default:
			return c.ListMyVariables(ctx)
		}
	}
	setVar := func(k, v string) (client.Variable, error) {
		switch {
		case wsID != "":
			return c.SetWorkspaceVariable(ctx, wsID, k, v)
		case clID != "":
			return c.SetClusterVariable(ctx, clID, k, v)
		default:
			return c.SetMyVariable(ctx, k, v)
		}
	}
	delVar := func(k string) error {
		switch {
		case wsID != "":
			return c.DeleteWorkspaceVariable(ctx, wsID, k)
		case clID != "":
			return c.DeleteClusterVariable(ctx, clID, k)
		default:
			return c.DeleteMyVariable(ctx, k)
		}
	}

	switch sub {
	case "ls", "list":
		vars, err := listVars()
		if err != nil {
			return err
		}
		return env.render(vars, func(w *tabwriter.Writer) {
			_, _ = fmt.Fprintln(w, "NAME\tVALUE\tUPDATED")
			for _, v := range vars {
				_, _ = fmt.Fprintf(w, "%s\t%s\t%s\n", v.Name, v.Value, v.UpdatedAt.Format("2006-01-02 15:04"))
			}
		})
	case "set":
		if fs.NArg() == 0 {
			return errors.New("usage: idkctl var set [--workspace ws] KEY=VALUE [KEY=VALUE]")
		}
		for _, pair := range fs.Args() {
			k, v, ok := strings.Cut(pair, "=")
			if !ok || k == "" {
				return fmt.Errorf("expected KEY=VALUE, got %q", pair)
			}
			if _, err := setVar(k, v); err != nil {
				return err
			}
		}
		return nil
	case "rm", "delete", "unset":
		if fs.NArg() == 0 {
			return errors.New("usage: idkctl var rm [--workspace ws] KEY [KEY]")
		}
		for _, k := range fs.Args() {
			if err := delVar(k); err != nil {
				return err
			}
		}
		return nil
	case "pull":
		vars, err := listVars()
		if err != nil {
			return err
		}
		var out strings.Builder
		for _, v := range vars {
			fmt.Fprintf(&out, "%s=%s\n", v.Name, v.Value)
		}
		if fs.NArg() > 0 && fs.Arg(0) != "-" {
			return os.WriteFile(fs.Arg(0), []byte(out.String()), 0o600)
		}
		_, err = env.stdout.Write([]byte(out.String()))
		return err
	case "push":
		if fs.NArg() == 0 {
			return errors.New("usage: idkctl var push [--workspace ws] <.env-file>")
		}
		f, err := os.Open(fs.Arg(0))
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		scanner := bufio.NewScanner(f)
		count := 0
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			line = strings.TrimPrefix(line, "export ")
			k, v, ok := strings.Cut(line, "=")
			if !ok {
				continue
			}
			k = strings.TrimSpace(k)
			v = strings.Trim(strings.TrimSpace(v), `"'`)
			if _, err := setVar(k, v); err != nil {
				return err
			}
			count++
		}
		if err := scanner.Err(); err != nil {
			return err
		}
		_, err = fmt.Fprintf(env.stdout, "Pushed %d variables\n", count)
		return err
	default:
		return fmt.Errorf("unknown var subcommand %q (want ls, set, rm, pull, push)", sub)
	}
}
