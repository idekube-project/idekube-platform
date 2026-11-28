package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/client"
)

func contextNameFromURL(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		return "default"
	}
	host, _, _ := strings.Cut(u.Host, ":")
	return strings.ToLower(host)
}

func normalizeServerURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("server URL is required, e.g. https://idekube.example.org")
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	parsed, err := url.Parse(raw)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || parsed.Hostname() == "" {
		return "", fmt.Errorf("invalid server URL %q", raw)
	}
	return strings.TrimRight(parsed.Scheme+"://"+parsed.Host+parsed.Path, "/"), nil
}

func validateBrowserURL(targetURL string) (string, error) {
	if targetURL == "" || strings.HasPrefix(targetURL, "-") {
		return "", fmt.Errorf("refusing to open invalid URL %q", targetURL)
	}
	for _, r := range targetURL {
		if r < 0x20 || r == 0x7f {
			return "", fmt.Errorf("refusing to open URL containing control characters")
		}
	}
	if strings.TrimSpace(targetURL) != targetURL {
		return "", fmt.Errorf("refusing to open invalid URL %q", targetURL)
	}
	parsed, err := url.Parse(targetURL)
	if err != nil || parsed.Opaque != "" || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || parsed.Hostname() == "" {
		return "", fmt.Errorf("refusing to open non-http(s) URL %q", targetURL)
	}
	return parsed.String(), nil
}

func openBrowser(ctx context.Context, targetURL string) error {
	validated, err := validateBrowserURL(targetURL)
	if err != nil {
		return err
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.CommandContext(ctx, "open", validated)
	case "windows":
		cmd = exec.CommandContext(ctx, "rundll32", "url.dll,FileProtocolHandler", validated)
	default:
		cmd = exec.CommandContext(ctx, "xdg-open", validated)
	}
	return cmd.Start()
}

func cmdLogin(ctx context.Context, env *cliEnv, args []string) error {
	fs := newFlagSet(env, "idkctl login")
	token := fs.String("token", "", "Authenticate directly with an existing idk_ API token")
	name := fs.String("name", "", "Name for the newly issued API token")
	scopesRaw := fs.String("scopes", "", "Comma-separated token scopes (empty requests full access)")
	days := fs.Int("days", 90, "Token expiration in days (0 for no expiration)")
	noBrowser := fs.Bool("no-browser", false, "Do not open the browser automatically")
	ctxFlag := fs.String("as", "", "Context name to save as (defaults to hostname)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	rawURL := env.urlFlag
	if fs.NArg() > 0 {
		rawURL = fs.Arg(0)
	}
	if rawURL == "" {
		existing, _, _, _, _ := env.resolveEndpoint()
		rawURL = existing
	}
	serverURL, err := normalizeServerURL(rawURL)
	if err != nil {
		return err
	}

	issuedToken := strings.TrimSpace(cmp.Or(*token, env.tokenFlag))
	if issuedToken == "" {
		host, _ := os.Hostname()
		tokenName := strings.TrimSpace(*name)
		if tokenName == "" {
			tokenName = "idkctl (" + cmp.Or(host, runtime.GOOS) + ")"
		}
		var scopes []string
		if strings.TrimSpace(*scopesRaw) != "" {
			for part := range strings.SplitSeq(*scopesRaw, ",") {
				if s := strings.TrimSpace(part); s != "" {
					scopes = append(scopes, s)
				}
			}
		}
		var expDays *int
		if *days > 0 {
			d := *days
			expDays = &d
		}
		unauth := client.New(serverURL, "")
		challenge, err := unauth.StartDeviceAuth(ctx, client.DeviceStart{
			Name:          tokenName,
			Scopes:        scopes,
			ExpiresInDays: expDays,
		})
		if err != nil {
			return err
		}
		verifyURL := challenge.VerificationURIComplete
		if strings.HasPrefix(verifyURL, "/") {
			verifyURL = serverURL + verifyURL
		}
		validVerifyURL, err := validateBrowserURL(verifyURL)
		if err != nil {
			return fmt.Errorf("server returned unsafe verification URL: %w", err)
		}
		_, _ = fmt.Fprintf(env.stderr, "Device confirmation code: %s\nOpen this URL to authorize:\n  %s\n", challenge.UserCode, validVerifyURL)
		if !*noBrowser {
			_ = openBrowser(ctx, validVerifyURL)
		}
		interval := time.Duration(max(1, challenge.Interval)) * time.Second
		deadline := time.Now().Add(time.Duration(challenge.ExpiresIn) * time.Second)
		for {
			if time.Now().After(deadline) {
				return errors.New("device authorization timed out")
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(interval):
			}
			redeemed, err := unauth.PollDeviceToken(ctx, challenge.DeviceCode)
			if err == nil {
				issuedToken = redeemed.Token
				break
			}
			if client.IsCode(err, "authorization_pending") {
				continue
			}
			return err
		}
	}

	authed := client.New(serverURL, issuedToken)
	me, err := authed.Me(ctx)
	if err != nil {
		return fmt.Errorf("verifying token: %w", err)
	}

	ctxName := cmp.Or(*ctxFlag, env.contextFlag, contextNameFromURL(serverURL))
	if err := env.updateConfig(func(cfg *FileConfig) error {
		entry := cfg.Contexts[ctxName]
		entry.URL = serverURL
		entry.Token = issuedToken
		if env.teamFlag != "" {
			entry.Team = env.teamFlag
		}
		cfg.Contexts[ctxName] = entry
		cfg.CurrentContext = ctxName
		return nil
	}); err != nil {
		return err
	}
	if env.quiet {
		_, err = fmt.Fprintln(env.stdout, me.Username)
		return err
	}
	_, err = fmt.Fprintf(env.stdout, "Signed in to %s as %s (context %q)\n", serverURL, me.Username, ctxName)
	return err
}

func cmdLogout(env *cliEnv, args []string) error {
	target := env.contextFlag
	if len(args) > 0 {
		target = args[0]
	}
	if err := env.updateConfig(func(cfg *FileConfig) error {
		if target == "" {
			target = cfg.CurrentContext
		}
		if target == "" {
			return errors.New("no active context")
		}
		delete(cfg.Contexts, target)
		if cfg.CurrentContext == target {
			cfg.CurrentContext = ""
			for _, next := range sortedContextNames(cfg.Contexts) {
				cfg.CurrentContext = next
				break
			}
		}
		return nil
	}); err != nil {
		return err
	}
	_, err := fmt.Fprintf(env.stdout, "Removed context %q\n", target)
	return err
}

func cmdWhoami(ctx context.Context, env *cliEnv, _ []string) error {
	c, _, err := env.apiClient(true)
	if err != nil {
		return err
	}
	me, err := c.Me(ctx)
	if err != nil {
		return err
	}
	if env.quiet {
		_, err = fmt.Fprintln(env.stdout, me.Username)
		return err
	}
	return env.render(me, func(w *tabwriter.Writer) {
		_, _ = fmt.Fprintf(w, "SERVER:\t%s\n", c.BaseURL)
		_, _ = fmt.Fprintf(w, "USERNAME:\t%s\n", me.Username)
		_, _ = fmt.Fprintf(w, "ID:\t%s\n", me.ID)
		_, _ = fmt.Fprintf(w, "ROLES:\t%s\n", strings.Join(me.Roles, ", "))
		scopes := "full access"
		if len(me.TokenScopes) > 0 {
			scopes = strings.Join(me.TokenScopes, ", ")
		}
		_, _ = fmt.Fprintf(w, "TOKEN SCOPES:\t%s\n", scopes)
		if me.PersonalTeamID != nil {
			_, _ = fmt.Fprintf(w, "PERSONAL TEAM:\t%s\n", me.PersonalTeamID)
		}
	})
}

func cmdContext(env *cliEnv, args []string) error {
	sub := "ls"
	if len(args) > 0 {
		sub = args[0]
		args = args[1:]
	}
	cfg, err := env.loadConfig()
	if err != nil {
		return err
	}
	switch sub {
	case "ls", "list":
		names := sortedContextNames(cfg.Contexts)
		type item struct {
			Name    string `json:"name"`
			URL     string `json:"url"`
			Team    string `json:"team,omitempty"`
			Current bool   `json:"current"`
		}
		items := make([]item, len(names))
		for i, n := range names {
			c := cfg.Contexts[n]
			items[i] = item{Name: n, URL: c.URL, Team: c.Team, Current: n == cfg.CurrentContext}
		}
		return env.render(items, func(w *tabwriter.Writer) {
			_, _ = fmt.Fprintln(w, "CURRENT\tNAME\tURL\tDEFAULT TEAM")
			for _, it := range items {
				mark := ""
				if it.Current {
					mark = "*"
				}
				_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", mark, it.Name, it.URL, it.Team)
			}
		})
	case "use":
		if len(args) == 0 {
			return errors.New("usage: idkctl context use <name>")
		}
		if err := env.updateConfig(func(cfg *FileConfig) error {
			if _, ok := cfg.Contexts[args[0]]; !ok {
				return fmt.Errorf("context %q does not exist", args[0])
			}
			cfg.CurrentContext = args[0]
			return nil
		}); err != nil {
			return err
		}
		_, err = fmt.Fprintf(env.stdout, "Switched to context %q\n", args[0])
		return err
	case "rm", "delete":
		if len(args) == 0 {
			return errors.New("usage: idkctl context rm <name>")
		}
		return cmdLogout(env, args[:1])
	default:
		return fmt.Errorf("unknown context subcommand %q (want ls, use, rm)", sub)
	}
}

func cmdToken(ctx context.Context, env *cliEnv, args []string) error {
	sub := "ls"
	if len(args) > 0 {
		sub = args[0]
		args = args[1:]
	}
	c, _, err := env.apiClient(true)
	if err != nil {
		return err
	}
	switch sub {
	case "ls", "list":
		tokens, err := c.ListMyTokens(ctx)
		if err != nil {
			return err
		}
		if env.quiet {
			for _, t := range tokens {
				_, _ = fmt.Fprintln(env.stdout, t.ID)
			}
			return nil
		}
		return env.render(tokens, func(w *tabwriter.Writer) {
			_, _ = fmt.Fprintln(w, "ID\tNAME\tPREFIX\tSCOPES\tEXPIRES")
			for _, t := range tokens {
				scopes := "full"
				if len(t.Scopes) > 0 {
					scopes = strings.Join(t.Scopes, ",")
				}
				exp := "never"
				if t.ExpiresAt != nil {
					exp = t.ExpiresAt.Format(time.RFC3339)
				}
				_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", t.ID, t.Name, t.Prefix, scopes, exp)
			}
		})
	case "rm", "delete", "revoke":
		if len(args) == 0 {
			return errors.New("usage: idkctl token rm <token_id>")
		}
		id, err := uuid.Parse(args[0])
		if err != nil {
			return err
		}
		return c.DeleteMyToken(ctx, id)
	default:
		return fmt.Errorf("unknown token subcommand %q (want ls, rm)", sub)
	}
}

func cmdSSHKey(ctx context.Context, env *cliEnv, args []string) error {
	sub := "ls"
	if len(args) > 0 {
		sub = args[0]
		args = args[1:]
	}
	c, _, err := env.apiClient(true)
	if err != nil {
		return err
	}
	switch sub {
	case "ls", "list":
		keys, err := c.ListMySSHKeys(ctx)
		if err != nil {
			return err
		}
		return env.render(keys, func(w *tabwriter.Writer) {
			_, _ = fmt.Fprintln(w, "ID\tNAME\tFINGERPRINT\tCREATED")
			for _, k := range keys {
				_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", k.ID, k.Name, k.Fingerprint, k.CreatedAt.Format("2006-01-02"))
			}
		})
	case "add":
		fs := newFlagSet(env, "idkctl ssh-key add")
		name := fs.String("name", "", "Key label")
		if err := fs.Parse(args); err != nil {
			return err
		}
		if fs.NArg() == 0 {
			return errors.New("usage: idkctl ssh-key add [--name label] <path-to-pubkey-or-key-line>")
		}
		content := fs.Arg(0)
		if raw, err := os.ReadFile(content); err == nil {
			content = strings.TrimSpace(string(raw))
		}
		key, err := c.AddMySSHKey(ctx, client.SSHKeyCreate{Name: *name, PublicKey: content})
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(env.stdout, "%s (%s)\n", key.ID, key.Fingerprint)
		return err
	case "rm", "delete":
		if len(args) == 0 {
			return errors.New("usage: idkctl ssh-key rm <key_id>")
		}
		id, err := uuid.Parse(args[0])
		if err != nil {
			return err
		}
		return c.DeleteMySSHKey(ctx, id)
	default:
		return fmt.Errorf("unknown ssh-key subcommand %q (want ls, add, rm)", sub)
	}
}
