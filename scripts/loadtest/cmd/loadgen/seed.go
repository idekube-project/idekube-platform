package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
)

func runSeed(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("seed", flag.ExitOnError)
	cfg := bindCommonFlags(fs)
	students := fs.Int("students", 10000, "Number of students to seed")
	teachers := fs.Int("teachers", 100, "Number of teachers to seed")
	courses := fs.Int("courses", 100, "Number of course teams to seed")
	dauCount := fs.Int("dau", 2000, "Number of active DAU students issued live API tokens")
	courseWS := fs.Int("course-workspaces", 8000, "Stopped workspaces seeded across course teams")
	lmsWS := fs.Int("lms-workspaces", 2000, "Stopped workspaces seeded in the LMS mega-course team")
	totalPVCs := fs.Int("pvcs", 18000, "Total volumes & Bound kwok-sfs PVCs to seed (mounted + historical unmounted)")
	pvcWorkers := fs.Int("pvc-workers", 64, "Parallel workers creating Kubernetes PVCs")
	_ = fs.Parse(args)

	if cfg.pgURL == "" || cfg.adminPass == "" || cfg.cpIP == "" || cfg.workerIP == "" {
		return fmt.Errorf("seed requires --pg-url, --admin-password, --cp-ip, and --worker-ip")
	}

	t0 := time.Now()
	api := newAPIClient(cfg, 30*time.Second)
	adminTok, err := api.login(ctx, cfg.adminUser, cfg.adminPass, "10.99.0.1")
	if err != nil {
		return fmt.Errorf("admin login: %w", err)
	}

	workerID := cfg.workerID
	if workerID == "" {
		var workers []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		}
		code, raw, err := api.doJSON(ctx, http.MethodGet, "/v1/workers", nil, reqOpts{token: adminTok}, &workers)
		if err != nil || code != http.StatusOK {
			return fmt.Errorf("listing workers: code=%d err=%v body=%s", code, err, truncate(string(raw), 200))
		}
		for _, w := range workers {
			if w.Name == cfg.workerName {
				workerID = w.ID
				break
			}
		}
		if workerID == "" {
			return fmt.Errorf("worker %q not found", cfg.workerName)
		}
	}

	pool, err := pgxpool.New(ctx, cfg.pgURL)
	if err != nil {
		return fmt.Errorf("connecting postgres: %w", err)
	}
	defer pool.Close()

	// 1. Seed 6 realistic global published templates via API
	fmt.Printf("[seed] Ensuring 6 loadtest templates via API...\n")
	templateDefs := []struct {
		name string
		yaml string
	}{
		{"loadtest-student-ide", "name: loadtest-student-ide\ndescription: Student VS Code loadtest template\ntags: [vscode, loadtest]\nimage: kwok/idekube-student:v1\nport: 8888\nresources:\n  cpu: 2\n  memory: 4Gi\n  storage: 20Gi\nendpoints:\n  - name: IDE\n    path: /\n"},
		{"loadtest-jupyter-course", "name: loadtest-jupyter-course\ndescription: Course JupyterLab loadtest template\ntags: [jupyter, loadtest]\nimage: kwok/idekube-jupyter:v1\nport: 8888\nresources:\n  cpu: 2\n  memory: 4Gi\n  storage: 20Gi\nendpoints:\n  - name: Jupyter\n    path: /\n"},
		{"loadtest-coder-lab", "name: loadtest-coder-lab\ndescription: Coder lab loadtest template\ntags: [coder, loadtest]\nimage: kwok/idekube-coder:v1\nport: 8888\nresources:\n  cpu: 2\n  memory: 4Gi\n  storage: 20Gi\nendpoints:\n  - name: Coder\n    path: /\n"},
		{"loadtest-agent-bg", "name: loadtest-agent-bg\ndescription: Background AI agent loadtest template\ntags: [agent, loadtest]\nimage: kwok/idekube-agent:v1\nport: 8888\nresources:\n  cpu: 1\n  memory: 2Gi\n  storage: 20Gi\nendpoints:\n  - name: Agent\n    path: /\n"},
		{"loadtest-teacher-master", "name: loadtest-teacher-master\ndescription: Teacher master loadtest template\ntags: [teacher, loadtest]\nimage: kwok/idekube-teacher:v1\nport: 8888\nresources:\n  cpu: 4\n  memory: 8Gi\n  storage: 40Gi\nendpoints:\n  - name: IDE\n    path: /\n"},
		{"loadtest-gpu-ml", "name: loadtest-gpu-ml\ndescription: ML lab loadtest template\ntags: [ml, loadtest]\nimage: kwok/idekube-ml:v1\nport: 8888\nresources:\n  cpu: 4\n  memory: 8Gi\n  storage: 40Gi\nendpoints:\n  - name: Notebook\n    path: /\n"},
	}

	var existingTpls struct {
		Items []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"items"`
	}
	_, _, _ = api.doJSON(ctx, http.MethodGet, "/v1/templates?limit=200", nil, reqOpts{token: adminTok}, &existingTpls)
	tplByName := map[string]string{}
	for _, it := range existingTpls.Items {
		tplByName[it.Name] = it.ID
	}

	var tplIDs []string
	for _, td := range templateDefs {
		if id, ok := tplByName[td.name]; ok {
			tplIDs = append(tplIDs, id)
			continue
		}
		var created struct {
			ID string `json:"id"`
		}
		code, raw, err := api.doJSON(ctx, http.MethodPost, "/v1/templates",
			map[string]any{"global": true, "source": td.yaml, "submit": true},
			reqOpts{token: adminTok}, &created)
		if err != nil || (code != http.StatusCreated && code != http.StatusOK) {
			return fmt.Errorf("create template %s: HTTP %d err=%v body=%s", td.name, code, err, truncate(string(raw), 240))
		}
		// Approve revision 1 and set visibility=public so all students/teams can start it
		if c, r, e := api.doJSON(ctx, http.MethodPost, fmt.Sprintf("/v1/templates/%s/revisions/1/approve", created.ID),
			map[string]any{"note": "loadtest auto-approve"}, reqOpts{token: adminTok}, nil); e != nil || (c != http.StatusOK && c != http.StatusNoContent) {
			return fmt.Errorf("approve template %s: HTTP %d err=%v body=%s", td.name, c, e, truncate(string(r), 240))
		}
		if c, r, e := api.doJSON(ctx, http.MethodPatch, "/v1/templates/"+created.ID,
			map[string]any{"visibility": "public", "enabled": true}, reqOpts{token: adminTok}, nil); e != nil || c != http.StatusOK {
			return fmt.Errorf("publish template %s: HTTP %d err=%v body=%s", td.name, c, e, truncate(string(r), 240))
		}
		tplIDs = append(tplIDs, created.ID)
	}

	// Grab admin's valid Argon2id password_hash to reuse for bulk-seeded users (fast seeding)
	var sampleHash string
	if err := pool.QueryRow(ctx, "SELECT coalesce(password_hash, '') FROM users WHERE username = $1", cfg.adminUser).Scan(&sampleHash); err != nil {
		return fmt.Errorf("reading sample password hash: %w", err)
	}
	var defaultSpecJSON []byte
	if err := pool.QueryRow(ctx, "SELECT spec FROM template_revisions WHERE template_id = $1 AND number = 1", tplIDs[0]).Scan(&defaultSpecJSON); err != nil {
		return fmt.Errorf("reading default template spec: %w", err)
	}

	// 2. Create LMS service account via API and issue real delegated_subject token
	fmt.Printf("[seed] Ensuring LMS service account (lms-svc) & delegated_subject token...\n")
	lmsPass := "LoadtestLms!2026"
	var lmsUserID string
	err = pool.QueryRow(ctx, "SELECT id::text FROM users WHERE username = 'lms-svc'").Scan(&lmsUserID)
	if err != nil {
		var u struct {
			ID string `json:"id"`
		}
		code, raw, apiErr := api.doJSON(ctx, http.MethodPost, "/v1/users", map[string]any{
			"username":     "lms-svc",
			"password":     lmsPass,
			"email":        "lms-svc@loadtest.local",
			"display_name": "LMS Service Account",
			"roles":        []string{"admin"},
		}, reqOpts{token: adminTok}, &u)
		if apiErr != nil || (code != http.StatusCreated && code != http.StatusOK) {
			return fmt.Errorf("creating lms-svc: HTTP %d err=%v body=%s", code, apiErr, truncate(string(raw), 200))
		}
		lmsUserID = u.ID
	}
	lmsJWT, err := api.login(ctx, "lms-svc", lmsPass, "10.99.0.2")
	if err != nil {
		return fmt.Errorf("lms-svc login: %w", err)
	}
	// Step-up confirmation is required by POST /v1/users/me/tokens (modules/user/account.go:u.Confirmed)
	if c, r, e := api.doJSON(ctx, http.MethodPost, "/v1/auth/confirm", map[string]any{
		"method":   "password",
		"password": lmsPass,
	}, reqOpts{token: lmsJWT, xff: "10.99.0.2"}, nil); e != nil || c != http.StatusOK {
		return fmt.Errorf("confirming lms-svc session: HTTP %d err=%v body=%s", c, e, truncate(string(r), 200))
	}
	var lmsTokResp struct {
		Token string `json:"token"`
	}
	code, raw, err := api.doJSON(ctx, http.MethodPost, "/v1/users/me/tokens", map[string]any{
		"name":              fmt.Sprintf("lms-loadtest-%d", time.Now().Unix()),
		"delegated_subject": true,
		"client_id":         "lms-portal",
	}, reqOpts{token: lmsJWT, xff: "10.99.0.2"}, &lmsTokResp)
	if err != nil || (code != http.StatusCreated && code != http.StatusOK) || lmsTokResp.Token == "" {
		return fmt.Errorf("creating delegated_subject token for lms-svc: HTTP %d err=%v body=%s", code, err, truncate(string(raw), 200))
	}

	// 3. Bulk-seed 10k students, 100 teachers, 100 course teams + 1 LMS mega-course team in PostgreSQL
	fmt.Printf("[seed] Bulk-seeding %d students, %d teachers, %d course teams + 1 LMS mega-course in PostgreSQL...\n",
		*students, *teachers, *courses)

	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Clean any prior loadtest rows idempotently? Keep idempotent via deterministic UUIDs (v5-like MD5/SHA256)
	teacherIDs := make([]string, *teachers)
	for i := 0; i < *teachers; i++ {
		teacherIDs[i] = detUUID("teacher", i)
		uname := fmt.Sprintf("tch%03d", i)
		if _, err := tx.Exec(ctx, `
			INSERT INTO users (id, username, email, display_name, password_hash, status)
			VALUES ($1::uuid, $2, $3, $4, $5, 'active')
			ON CONFLICT (username) DO NOTHING`,
			teacherIDs[i], uname, uname+"@loadtest.local", fmt.Sprintf("Teacher %03d", i), sampleHash); err != nil {
			return fmt.Errorf("seed teacher %d: %w", i, err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO user_roles (user_id, role) VALUES ($1::uuid, 'user') ON CONFLICT DO NOTHING`, teacherIDs[i]); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO teams (id, name, description, personal_user_id, status)
			VALUES ($1::uuid, $2, 'Personal team', $3::uuid, 'active')
			ON CONFLICT (personal_user_id) DO NOTHING`,
			detUUID("teacher-personal", i), uname, teacherIDs[i]); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO team_members (team_id, user_id, role) VALUES ($1::uuid, $2::uuid, 'owner') ON CONFLICT DO NOTHING`,
			detUUID("teacher-personal", i), teacherIDs[i]); err != nil {
			return err
		}
	}

	// Bulk insert students using PostgreSQL COPY into staging temp tables -> ON CONFLICT DO NOTHING
	if _, err := tx.Exec(ctx, `
		CREATE TEMP TABLE _seed_users (id uuid, username varchar(64), email varchar(254), display_name varchar(128), password_hash varchar(256)) ON COMMIT DROP;
		CREATE TEMP TABLE _seed_teams (id uuid, name varchar(128), personal_user_id uuid, quota jsonb) ON COMMIT DROP;
		CREATE TEMP TABLE _seed_members (team_id uuid, user_id uuid, role varchar(16)) ON COMMIT DROP;
	`); err != nil {
		return err
	}

	studentIDs := make([]string, *students)
	studentPersonalIDs := make([]string, *students)
	userRows := make([][]any, *students)
	personalTeamRows := make([][]any, *students)
	personalMemberRows := make([][]any, *students)
	personalQuota := `{"workspaces":20,"cpu_m":32000,"memory_mb":65536,"storage_mb":204800,"archive_mb":512000,"gpu":0,"bandwidth_mbps":10000}`
	for i := 0; i < *students; i++ {
		uid := detUUID("student", i)
		tid := detUUID("student-personal", i)
		uname := fmt.Sprintf("stu%05d", i)
		studentIDs[i] = uid
		studentPersonalIDs[i] = tid
		userRows[i] = []any{uid, uname, uname + "@loadtest.local", fmt.Sprintf("Student %05d", i), sampleHash}
		personalTeamRows[i] = []any{tid, uname, uid, personalQuota}
		personalMemberRows[i] = []any{tid, uid, "owner"}
	}
	if _, err := tx.CopyFrom(ctx, pgx.Identifier{"_seed_users"}, []string{"id", "username", "email", "display_name", "password_hash"}, pgx.CopyFromRows(userRows)); err != nil {
		return fmt.Errorf("copy students: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO users (id, username, email, display_name, password_hash, status)
		SELECT id, username, email, display_name, password_hash, 'active' FROM _seed_users
		ON CONFLICT (username) DO NOTHING;
		INSERT INTO user_roles (user_id, role)
		SELECT id, 'user' FROM _seed_users ON CONFLICT DO NOTHING;
	`); err != nil {
		return fmt.Errorf("insert students: %w", err)
	}
	if _, err := tx.CopyFrom(ctx, pgx.Identifier{"_seed_teams"}, []string{"id", "name", "personal_user_id", "quota"}, pgx.CopyFromRows(personalTeamRows)); err != nil {
		return fmt.Errorf("copy personal teams: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO teams (id, name, description, personal_user_id, quota, status)
		SELECT id, name, 'Personal team', personal_user_id, quota, 'active' FROM _seed_teams
		ON CONFLICT (personal_user_id) DO NOTHING;
	`); err != nil {
		return fmt.Errorf("insert personal teams: %w", err)
	}
	if _, err := tx.CopyFrom(ctx, pgx.Identifier{"_seed_members"}, []string{"team_id", "user_id", "role"}, pgx.CopyFromRows(personalMemberRows)); err != nil {
		return fmt.Errorf("copy personal members: %w", err)
	}

	// Course teams (100 shared teams) + LMS mega-course team
	courseTeamIDs := make([]string, *courses)
	courseQuota := `{"workspaces":500,"cpu_m":1000000,"memory_mb":2097152,"storage_mb":10485760,"archive_mb":10485760,"gpu":16,"bandwidth_mbps":100000}`
	lmsQuota := `{"workspaces":5000,"cpu_m":10000000,"memory_mb":20971520,"storage_mb":104857600,"archive_mb":104857600,"gpu":64,"bandwidth_mbps":500000}`
	for c := 0; c < *courses; c++ {
		ctid := detUUID("course", c)
		courseTeamIDs[c] = ctid
		if _, err := tx.Exec(ctx, `
			INSERT INTO teams (id, name, description, quota, status, balance_millis)
			VALUES ($1::uuid, $2, $3, $4::jsonb, 'active', 100000000000)
			ON CONFLICT (id) DO UPDATE SET quota = EXCLUDED.quota, balance_millis = GREATEST(teams.balance_millis, EXCLUDED.balance_millis)`,
			ctid, fmt.Sprintf("course-%03d", c), fmt.Sprintf("Stress test course %03d", c), courseQuota); err != nil {
			return fmt.Errorf("seed course %d: %w", c, err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO _seed_members VALUES ($1::uuid, $2::uuid, 'owner')`, ctid, teacherIDs[c%*teachers]); err != nil {
			return err
		}
	}

	lmsTeamID := detUUID("lms-mega-course", 0)
	if _, err := tx.Exec(ctx, `
		INSERT INTO teams (id, name, description, quota, status, balance_millis)
		VALUES ($1::uuid, 'lms-mega-course', 'Single-service-account LMS hot-lock test team', $2::jsonb, 'active', 1000000000000)
		ON CONFLICT (id) DO UPDATE SET quota = EXCLUDED.quota, balance_millis = GREATEST(teams.balance_millis, EXCLUDED.balance_millis)`,
		lmsTeamID, lmsQuota); err != nil {
		return fmt.Errorf("seed lms team: %w", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO _seed_members VALUES ($1::uuid, $2::uuid, 'owner')`, lmsTeamID, lmsUserID); err != nil {
		return err
	}

	// Assign every student to a course team (100 students per course)
	courseMemberRows := make([][]any, *students)
	for i := 0; i < *students; i++ {
		courseMemberRows[i] = []any{courseTeamIDs[i%*courses], studentIDs[i], "member"}
	}
	if _, err := tx.CopyFrom(ctx, pgx.Identifier{"_seed_members"}, []string{"team_id", "user_id", "role"}, pgx.CopyFromRows(courseMemberRows)); err != nil {
		return fmt.Errorf("copy course members: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO team_members (team_id, user_id, role)
		SELECT team_id, user_id, role FROM _seed_members
		ON CONFLICT (team_id, user_id) DO NOTHING;
	`); err != nil {
		return fmt.Errorf("insert team members: %w", err)
	}

	// 4. Issue 2,000 live API tokens (idk_...) for the DAU cohort directly into api_tokens
	if *dauCount > *students {
		*dauCount = *students
	}
	fmt.Printf("[seed] Minting %d DAU API tokens (idk_...)...\n", *dauCount)
	dauAccounts := make([]seededAccount, *dauCount)
	if _, err := tx.Exec(ctx, `
		CREATE TEMP TABLE _seed_tokens (id uuid, user_id uuid, name varchar(128), token_hash bytea, prefix varchar(16)) ON COMMIT DROP;
	`); err != nil {
		return err
	}
	tokRows := make([][]any, *dauCount)
	for i := 0; i < *dauCount; i++ {
		rawTok := "idk_" + detHex("dau-token", i, 32)
		sum := sha256.Sum256([]byte(rawTok))
		tokRows[i] = []any{detUUID("dau-token-id", i), studentIDs[i], "loadtest-dau", sum[:], rawTok[:12]}
		dauAccounts[i] = seededAccount{
			UserID:   studentIDs[i],
			Username: fmt.Sprintf("stu%05d", i),
			Token:    rawTok,
			TeamID:   studentPersonalIDs[i],
			CourseID: courseTeamIDs[i%*courses],
		}
	}
	if _, err := tx.CopyFrom(ctx, pgx.Identifier{"_seed_tokens"}, []string{"id", "user_id", "name", "token_hash", "prefix"}, pgx.CopyFromRows(tokRows)); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO api_tokens (id, user_id, name, token_hash, prefix, scopes)
		SELECT id, user_id, name, token_hash, prefix, '{}' FROM _seed_tokens
		ON CONFLICT (token_hash) DO NOTHING;
	`); err != nil {
		return fmt.Errorf("insert dau api tokens: %w", err)
	}

	// 5. Bulk-seed stopped workspaces (8,000 course + 2,000 LMS = 10,000) & 18,000 volumes
	totalWS := *courseWS + *lmsWS
	if *totalPVCs < totalWS {
		*totalPVCs = totalWS
	}
	fmt.Printf("[seed] Bulk-seeding %d stopped workspaces (%d course + %d LMS) & %d volumes in PostgreSQL...\n",
		totalWS, *courseWS, *lmsWS, *totalPVCs)

	if _, err := tx.Exec(ctx, `
		CREATE TEMP TABLE _seed_ws (
			id varchar(16), name varchar(128), template_id uuid, spec jsonb,
			cpu_m integer, memory_mb integer, team_id uuid, created_by uuid,
			worker_id uuid, access_token varchar(64), sidecar_token varchar(64)
		) ON COMMIT DROP;
		CREATE TEMP TABLE _seed_vols (
			id varchar(16), name varchar(128), size_mb bigint, class varchar(128),
			team_id uuid, created_by uuid, worker_id uuid
		) ON COMMIT DROP;
		CREATE TEMP TABLE _seed_mounts (
			volume_id varchar(16), workspace_id varchar(16), mount_path varchar(256)
		) ON COMMIT DROP;
	`); err != nil {
		return err
	}

	courseWorkspaces := make([]seededWorkspace, 0, *courseWS)
	lmsWorkspaces := make([]seededWorkspace, 0, *lmsWS)
	wsRows := make([][]any, 0, totalWS)
	volRows := make([][]any, 0, *totalPVCs)
	mountRows := make([][]any, 0, totalWS)
	type pvcMeta struct {
		volID  string
		sizeMB int64
	}
	pvcList := make([]pvcMeta, 0, *totalPVCs)

	for i := 0; i < *courseWS; i++ {
		wid := fmt.Sprintf("ltc%06d", i)
		vid := fmt.Sprintf("ltvc%06d", i)
		courseIdx := i % *courses
		stuIdx := i % *dauCount
		// Ensure the student belongs to that course so their DAU token can start it directly
		stuIdx = (courseIdx + (i / *courses) * *courses) % *dauCount
		if stuIdx%*courses != courseIdx {
			stuIdx = courseIdx % *dauCount
		}
		acc := dauAccounts[stuIdx]
		tplID := tplIDs[i%len(tplIDs)]
		wsRows = append(wsRows, []any{
			wid, fmt.Sprintf("ws-course-%03d-%04d", courseIdx, i), tplID, defaultSpecJSON,
			int32(2000), int32(4096), courseTeamIDs[courseIdx], acc.UserID,
			workerID, detHex("ws-acc", i, 24), detHex("ws-side", i, 24),
		})
		volRows = append(volRows, []any{vid, "home-" + wid, int64(20480), "standard", courseTeamIDs[courseIdx], acc.UserID, workerID})
		mountRows = append(mountRows, []any{vid, wid, "/home/idekube"})
		pvcList = append(pvcList, pvcMeta{volID: vid, sizeMB: 20480})
		courseWorkspaces = append(courseWorkspaces, seededWorkspace{
			ID: wid, TeamID: courseTeamIDs[courseIdx], UserID: acc.UserID, Token: acc.Token, Course: courseIdx,
		})
	}
	for i := 0; i < *lmsWS; i++ {
		wid := fmt.Sprintf("ltl%06d", i)
		vid := fmt.Sprintf("ltvl%06d", i)
		wsRows = append(wsRows, []any{
			wid, fmt.Sprintf("ws-lms-%04d", i), tplIDs[0], defaultSpecJSON,
			int32(2000), int32(4096), lmsTeamID, lmsUserID,
			workerID, detHex("lms-acc", i, 24), detHex("lms-side", i, 24),
		})
		volRows = append(volRows, []any{vid, "home-" + wid, int64(20480), "standard", lmsTeamID, lmsUserID, workerID})
		mountRows = append(mountRows, []any{vid, wid, "/home/idekube"})
		pvcList = append(pvcList, pvcMeta{volID: vid, sizeMB: 20480})
		lmsWorkspaces = append(lmsWorkspaces, seededWorkspace{
			ID: wid, TeamID: lmsTeamID, UserID: lmsUserID, Token: lmsTokResp.Token, Course: -1,
		})
	}
	// Remaining historical unmounted volumes (matching production 7k–15k unmounted PVC footprint)
	unmounted := *totalPVCs - totalWS
	for i := 0; i < unmounted; i++ {
		vid := fmt.Sprintf("ltvh%06d", i)
		courseIdx := i % *courses
		volRows = append(volRows, []any{vid, fmt.Sprintf("hist-vol-%06d", i), int64(40960), "standard", courseTeamIDs[courseIdx], teacherIDs[courseIdx%*teachers], workerID})
		pvcList = append(pvcList, pvcMeta{volID: vid, sizeMB: 40960})
	}

	if _, err := tx.CopyFrom(ctx, pgx.Identifier{"_seed_ws"},
		[]string{"id", "name", "template_id", "spec", "cpu_m", "memory_mb", "team_id", "created_by", "worker_id", "access_token", "sidecar_token"},
		pgx.CopyFromRows(wsRows)); err != nil {
		return fmt.Errorf("copy workspaces: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO workspaces (id, name, template_id, template_revision, spec, cpu_m, memory_mb, desired, phase,
			generation, observed_generation, reconcile_at, team_id, created_by, worker_id, access_token, sidecar_token)
		SELECT id, name, template_id, 1, spec, cpu_m, memory_mb, 'stopped', 'stopped',
			1, 1, NULL, team_id, created_by, worker_id, access_token, sidecar_token
		FROM _seed_ws
		ON CONFLICT (id) DO NOTHING;
	`); err != nil {
		return fmt.Errorf("insert workspaces: %w", err)
	}
	if _, err := tx.CopyFrom(ctx, pgx.Identifier{"_seed_vols"},
		[]string{"id", "name", "size_mb", "class", "team_id", "created_by", "worker_id"},
		pgx.CopyFromRows(volRows)); err != nil {
		return fmt.Errorf("copy volumes: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO volumes (id, name, size_mb, class, phase, generation, observed_generation, reconcile_at,
			capacity_mb, bound_at, team_id, created_by, worker_id)
		SELECT id, name, size_mb, class, 'ready', 1, 1, NULL,
			size_mb, now(), team_id, created_by, worker_id
		FROM _seed_vols
		ON CONFLICT (id) DO NOTHING;
	`); err != nil {
		return fmt.Errorf("insert volumes: %w", err)
	}
	if _, err := tx.CopyFrom(ctx, pgx.Identifier{"_seed_mounts"},
		[]string{"volume_id", "workspace_id", "mount_path"},
		pgx.CopyFromRows(mountRows)); err != nil {
		return fmt.Errorf("copy mounts: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO volume_mounts (volume_id, shared, workspace_id, mount_path, read_only)
		SELECT volume_id, false, workspace_id, mount_path, false FROM _seed_mounts
		ON CONFLICT DO NOTHING;
	`); err != nil {
		return fmt.Errorf("insert mounts: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("committing seed transaction: %w", err)
	}
	fmt.Printf("[seed] PostgreSQL bulk seed committed in %s.\n", time.Since(t0).Round(time.Millisecond))

	// 6. Create all matching Kubernetes PVCs in ik-worker-kwok and wait for kwok-sim-responder to bind them
	fmt.Printf("[seed] Creating %d real kwok-sfs PVCs in namespace %s on ik-worker-kwok...\n", len(pvcList), cfg.workspacesNS)
	k8sCfg, err := clientcmd.BuildConfigFromFlags("", cfg.workerKubeconfig)
	if err != nil {
		return fmt.Errorf("loading worker kubeconfig %s: %w", cfg.workerKubeconfig, err)
	}
	k8sCfg.QPS = 600
	k8sCfg.Burst = 1200
	k8s, err := kubernetes.NewForConfig(k8sCfg)
	if err != nil {
		return err
	}

	// Discover existing PVCs first so reruns skip already-created ones in O(1)
	existingPVCs := map[string]bool{}
	list, err := k8s.CoreV1().PersistentVolumeClaims(cfg.workspacesNS).List(ctx, metav1.ListOptions{
		LabelSelector: "app.kubernetes.io/managed-by=idekube",
	})
	if err == nil {
		for i := range list.Items {
			existingPVCs[list.Items[i].Name] = true
		}
	}

	jobsCh := make(chan pvcMeta, len(pvcList))
	for _, p := range pvcList {
		if !existingPVCs["vol-"+p.volID] {
			jobsCh <- p
		}
	}
	close(jobsCh)
	toCreate := len(jobsCh)

	var createdCount, errCount atomic.Int64
	scName := "kwok-sfs"
	var wg sync.WaitGroup
	for w := 0; w < *pvcWorkers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for item := range jobsCh {
				pvc := &corev1.PersistentVolumeClaim{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "vol-" + item.volID,
						Namespace: cfg.workspacesNS,
						Labels: map[string]string{
							"app.kubernetes.io/managed-by": "idekube",
							"idekube.io/volume":            item.volID,
							"idekube.io/worker":            workerID,
						},
						Annotations: map[string]string{
							"idekube.io/generation": "1",
						},
					},
					Spec: corev1.PersistentVolumeClaimSpec{
						AccessModes:      []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce},
						StorageClassName: &scName,
						Resources: corev1.VolumeResourceRequirements{
							Requests: corev1.ResourceList{
								corev1.ResourceStorage: resource.MustParse(fmt.Sprintf("%dMi", item.sizeMB)),
							},
						},
					},
				}
				if _, err := k8s.CoreV1().PersistentVolumeClaims(cfg.workspacesNS).Create(ctx, pvc, metav1.CreateOptions{}); err != nil && !apierrors.IsAlreadyExists(err) {
					errCount.Add(1)
					continue
				}
				c := createdCount.Add(1)
				if c%2000 == 0 {
					fmt.Printf("  created %d/%d PVCs...\n", c, toCreate)
				}
			}
		}()
	}
	wg.Wait()
	if errCount.Load() > 0 {
		return fmt.Errorf("failed creating %d PVCs", errCount.Load())
	}

	// Wait until all seeded PVCs are Bound
	deadline := time.Now().Add(5 * time.Minute)
	var bound int
	for time.Now().Before(deadline) {
		all, err := k8s.CoreV1().PersistentVolumeClaims(cfg.workspacesNS).List(ctx, metav1.ListOptions{
			LabelSelector: "app.kubernetes.io/managed-by=idekube",
		})
		if err == nil {
			bound = 0
			for i := range all.Items {
				if all.Items[i].Status.Phase == corev1.ClaimBound {
					bound++
				}
			}
			if bound >= len(pvcList) {
				break
			}
			fmt.Printf("  waiting for PVCs to bind: %d/%d Bound...\n", bound, len(pvcList))
		}
		time.Sleep(3 * time.Second)
	}
	if bound < len(pvcList) {
		return fmt.Errorf("timed out waiting for PVCs to bind: %d/%d Bound", bound, len(pvcList))
	}

	// Verify a sample of DAU API tokens work end-to-end against /v1/users/me
	for i := 0; i < min(5, len(dauAccounts)); i++ {
		code, raw, err := api.doJSON(ctx, http.MethodGet, "/v1/users/me", nil,
			reqOpts{token: dauAccounts[i].Token, xff: syntheticIP(i)}, nil)
		if err != nil || code != http.StatusOK {
			return fmt.Errorf("verifying DAU token %d: HTTP %d err=%v body=%s", i, code, err, truncate(string(raw), 160))
		}
	}

	state := &seedState{
		SeededAt:         time.Now().UTC(),
		WorkerID:         workerID,
		WorkerName:       cfg.workerName,
		TemplateIDs:      tplIDs,
		DefaultTemplate:  tplIDs[0],
		CourseTeamIDs:    courseTeamIDs,
		LMSTeamID:        lmsTeamID,
		LMSUserID:        lmsUserID,
		LMSToken:         lmsTokResp.Token,
		LMSClientID:      "lms-portal",
		Students:         *students,
		Teachers:         *teachers,
		TotalPVCs:        bound,
		DAUAccounts:      dauAccounts,
		CourseWorkspaces: courseWorkspaces,
		LMSWorkspaces:    lmsWorkspaces,
	}
	if err := saveJSON(cfg.stateFile, state); err != nil {
		return err
	}

	out, _ := json.MarshalIndent(map[string]any{
		"status":            "seeded",
		"duration_s":        int(time.Since(t0).Seconds()),
		"students":          *students,
		"teachers":          *teachers,
		"courses":           *courses,
		"dau_tokens":        len(dauAccounts),
		"course_workspaces": len(courseWorkspaces),
		"lms_workspaces":    len(lmsWorkspaces),
		"bound_pvcs":        bound,
		"state_file":        cfg.stateFile,
	}, "", "  ")
	fmt.Println(string(out))
	return nil
}

func detUUID(kind string, idx int) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("idekube-loadtest:%s:%d", kind, idx)))
	sum[6] = (sum[6] & 0x0f) | 0x40
	sum[8] = (sum[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", sum[0:4], sum[4:6], sum[6:8], sum[8:10], sum[10:16])
}

func detHex(kind string, idx, nBytes int) string {
	var buf []byte
	for round := 0; len(buf) < nBytes; round++ {
		sum := sha256.Sum256([]byte(fmt.Sprintf("idekube-loadtest:%s:%d:%d", kind, idx, round)))
		buf = append(buf, sum[:]...)
	}
	return hex.EncodeToString(buf[:nBytes])
}

func randSuffix(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
