package client

import (
	"time"

	"github.com/google/uuid"
)

// Page is a paginated list returned by list endpoints.
type Page[T any] struct {
	Items []T   `json:"items"`
	Total int64 `json:"total"`
}

// BatchFailure describes why one item of a batch operation failed.
type BatchFailure struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// BatchResult reports per-item outcomes of a batch request.
type BatchResult struct {
	Succeeded []string                `json:"succeeded"`
	Failed    map[string]BatchFailure `json:"failed"`
}

// ListOptions holds common paging and search filters.
type ListOptions struct {
	Limit  int
	Offset int
	Q      string
	All    bool
}

// Tokens holds a session's access and refresh token pair.
type Tokens struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`
}

// LoginResult is the response of POST /v1/auth/login.
type LoginResult struct {
	Tokens *Tokens `json:"tokens"`
	MFA    *struct {
		Ticket  string   `json:"ticket"`
		Methods []string `json:"methods"`
	} `json:"mfa"`
}

// DeviceStart initiates a browser-assisted CLI or headless login.
type DeviceStart struct {
	Name          string   `json:"name"`
	Scopes        []string `json:"scopes,omitempty"`
	ExpiresInDays *int     `json:"expires_in_days,omitempty"`
}

// DeviceChallenge is returned by POST /v1/auth/device.
type DeviceChallenge struct {
	DeviceCode              string `json:"device_code"`
	UserCode                string `json:"user_code"`
	VerificationURI         string `json:"verification_uri"`
	VerificationURIComplete string `json:"verification_uri_complete"`
	ExpiresIn               int    `json:"expires_in"`
	Interval                int    `json:"interval"`
}

// APIToken describes an API token without its secret.
type APIToken struct {
	ID         uuid.UUID  `json:"id"`
	Name       string     `json:"name"`
	Prefix     string     `json:"prefix"`
	Scopes     []string   `json:"scopes"`
	ExpiresAt  *time.Time `json:"expires_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
	CreatedAt  time.Time  `json:"created_at"`
}

// APITokenCreate creates a personal API token.
type APITokenCreate struct {
	Name          string   `json:"name"`
	Scopes        []string `json:"scopes,omitempty"`
	ExpiresInDays *int     `json:"expires_in_days,omitempty"`
}

// APITokenCreated includes the one-time secret token string.
type APITokenCreated struct {
	APIToken
	Token string `json:"token"`
}

// SSHKey describes an SSH public key on an account.
type SSHKey struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	PublicKey   string    `json:"public_key"`
	Fingerprint string    `json:"fingerprint"`
	CreatedAt   time.Time `json:"created_at"`
}

// SSHKeyCreate adds an SSH public key to the caller's account.
type SSHKeyCreate struct {
	Name      string `json:"name,omitempty"`
	PublicKey string `json:"public_key"`
}

// User describes a platform account.
type User struct {
	ID             uuid.UUID  `json:"id"`
	Username       string     `json:"username"`
	Email          *string    `json:"email"`
	DisplayName    string     `json:"display_name"`
	Roles          []string   `json:"roles"`
	Status         string     `json:"status"`
	Source         string     `json:"source"`
	CreatedAt      time.Time  `json:"created_at"`
	LastLoginAt    *time.Time `json:"last_login_at"`
	AvatarURL      *string    `json:"avatar_url"`
	PersonalTeamID *uuid.UUID `json:"personal_team_id"`
	Tags           []string   `json:"tags,omitempty"`
	Note           *string    `json:"note,omitempty"`
}

// Me describes the authenticated caller.
type Me struct {
	User
	Permissions  []string `json:"permissions"`
	TokenScopes  []string `json:"token_scopes"`
	HasPassword  bool     `json:"has_password"`
	Locale       string   `json:"locale"`
	Impersonator *struct {
		ID       uuid.UUID `json:"id"`
		Username string    `json:"username"`
		Until    time.Time `json:"until"`
	} `json:"impersonator"`
}

// UserCreate creates a local account.
type UserCreate struct {
	Username    string   `json:"username"`
	Password    *string  `json:"password,omitempty"`
	Email       *string  `json:"email,omitempty"`
	DisplayName string   `json:"display_name,omitempty"`
	Roles       []string `json:"roles,omitempty"`
}

// UserUpdate modifies an account.
type UserUpdate struct {
	Password    *string   `json:"password,omitempty"`
	Email       *string   `json:"email,omitempty"`
	DisplayName *string   `json:"display_name,omitempty"`
	Roles       []string  `json:"roles,omitempty"`
	Status      *string   `json:"status,omitempty"`
	Tags        *[]string `json:"tags,omitempty"`
	Note        *string   `json:"note,omitempty"`
}

// Role describes a built-in or custom role.
type Role struct {
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Permissions []string  `json:"permissions"`
	Builtin     bool      `json:"builtin"`
	Holders     int64     `json:"holders"`
	CreatedAt   time.Time `json:"created_at"`
}

// Permission describes one capability declared by a module.
type Permission struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// Manager identifies a higher-level owner such as a multi-node cluster.
type Manager struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Name string `json:"name"`
}

// WorkerRef summarizes the worker a workspace runs on.
type WorkerRef struct {
	ID     uuid.UUID `json:"id"`
	Name   string    `json:"name"`
	Title  string    `json:"title"`
	Online bool      `json:"online"`
}

// Endpoint describes a named HTTP path exposed by a workspace template.
type Endpoint struct {
	Name string  `json:"name"`
	Path string  `json:"path"`
	Kind string  `json:"kind,omitempty"`
	URL  *string `json:"url"`
}

// Mount specifies a volume mounted into a workspace or cluster.
type Mount struct {
	VolumeID  string `json:"volume_id"`
	MountPath string `json:"mount_path"`
	SubPath   string `json:"sub_path,omitempty"`
	ReadOnly  bool   `json:"read_only,omitempty"`
}

// Workspace describes a workspace returned by the API.
type Workspace struct {
	ID                    string         `json:"id"`
	TeamID                uuid.UUID      `json:"team_id"`
	TeamName              string         `json:"team_name"`
	Personal              bool           `json:"personal"`
	CreatedBy             *uuid.UUID     `json:"created_by"`
	CreatorName           string         `json:"creator_name"`
	Name                  string         `json:"name"`
	Description           string         `json:"description"`
	TemplateID            *uuid.UUID     `json:"template_id"`
	TemplateRevision      *int32         `json:"template_revision"`
	LatestRevision        *int32         `json:"latest_revision"`
	AutoUpgrade           bool           `json:"auto_upgrade"`
	SidecarOutdated       bool           `json:"sidecar_outdated"`
	Managed               *Manager       `json:"managed"`
	RequiredRevision      *int32         `json:"required_revision"`
	Image                 string         `json:"image"`
	CPUm                  int64          `json:"cpu_m"`
	MemoryMB              int64          `json:"memory_mb"`
	GPU                   int64          `json:"gpu"`
	Desired               string         `json:"desired"`
	Phase                 string         `json:"phase"`
	StatusCode            string         `json:"status_code"`
	StatusMessage         string         `json:"status_message"`
	IdleTimeoutS          int64          `json:"idle_timeout_s"`
	EffectiveIdleTimeoutS int64          `json:"effective_idle_timeout_s"`
	IdleStopAt            *time.Time     `json:"idle_stop_at"`
	StrictIdle            bool           `json:"strict_idle"`
	DisconnectTimeoutS    int64          `json:"disconnect_timeout_s"`
	DisconnectedAt        *time.Time     `json:"disconnected_at"`
	EffectiveMaxRuntimeS  int64          `json:"effective_max_runtime_s"`
	MaxRuntimeStopAt      *time.Time     `json:"max_runtime_stop_at"`
	LastActiveAt          time.Time      `json:"last_active_at"`
	StartedAt             *time.Time     `json:"started_at"`
	CreatedAt             time.Time      `json:"created_at"`
	URL                   *string        `json:"url"`
	Endpoints             []Endpoint     `json:"endpoints"`
	ShmMB                 int64          `json:"shm_mb"`
	BandwidthMbps         int64          `json:"bandwidth_mbps"`
	Accelerator           string         `json:"accelerator"`
	Accelerators          []string       `json:"accelerators"`
	SSHKeys               []string       `json:"ssh_keys"`
	Worker                WorkerRef      `json:"worker"`
	Extensions            map[string]any `json:"extensions"`
}

// WorkspaceCreate describes a new workspace request.
type WorkspaceCreate struct {
	Name          string         `json:"name"`
	Description   string         `json:"description,omitempty"`
	TemplateID    uuid.UUID      `json:"template_id"`
	CPUm          *int64         `json:"cpu_m,omitempty"`
	MemoryMB      *int64         `json:"memory_mb,omitempty"`
	GPU           *int64         `json:"gpu,omitempty"`
	Accelerator   string         `json:"accelerator,omitempty"`
	ShmMB         *int64         `json:"shm_mb,omitempty"`
	BandwidthMbps *int64         `json:"bandwidth_mbps,omitempty"`
	StorageMB     *int64         `json:"storage_mb,omitempty"`
	IdleTimeoutS  *int64         `json:"idle_timeout_s,omitempty"`
	VolumeClass   string         `json:"volume_class,omitempty"`
	Volumes       []Mount        `json:"volumes,omitempty"`
	Start         *bool          `json:"start,omitempty"`
	AutoUpgrade   *bool          `json:"auto_upgrade,omitempty"`
	TeamID        *uuid.UUID     `json:"team_id,omitempty"`
	WorkerID      *uuid.UUID     `json:"worker_id,omitempty"`
	SSHKeys       []string       `json:"ssh_keys,omitempty"`
	Extensions    map[string]any `json:"extensions,omitempty"`
}

// WorkspaceUpdate modifies a workspace.
type WorkspaceUpdate struct {
	Name          *string    `json:"name,omitempty"`
	Description   *string    `json:"description,omitempty"`
	TemplateID    *uuid.UUID `json:"template_id,omitempty"`
	CPUm          *int64     `json:"cpu_m,omitempty"`
	MemoryMB      *int64     `json:"memory_mb,omitempty"`
	GPU           *int64     `json:"gpu,omitempty"`
	Accelerator   *string    `json:"accelerator,omitempty"`
	ShmMB         *int64     `json:"shm_mb,omitempty"`
	IdleTimeoutS  *int64     `json:"idle_timeout_s,omitempty"`
	BandwidthMbps *int64     `json:"bandwidth_mbps,omitempty"`
	AutoUpgrade   *bool      `json:"auto_upgrade,omitempty"`
	SSHKeys       *[]string  `json:"ssh_keys,omitempty"`
	Mounts        *[]Mount   `json:"mounts,omitempty"`
}

// WorkspaceToken grants short-lived access to a workspace's gateway and sidecar.
type WorkspaceToken struct {
	Token     string    `json:"token"`
	URL       string    `json:"url"`
	ExpiresAt time.Time `json:"expires_at"`
}

// SessionOut holds a signed browser ticket URL to open a workspace.
type SessionOut struct {
	URL string `json:"url"`
}

// WorkspaceUsed reports live resource consumption of a single workspace.
type WorkspaceUsed struct {
	Measured bool      `json:"measured"`
	CPUm     int64     `json:"cpu_m"`
	MemoryMB int64     `json:"memory_mb"`
	RxBps    int64     `json:"rx_bps"`
	TxBps    int64     `json:"tx_bps"`
	At       time.Time `json:"at"`
}

// Variable is an environment variable on a profile, workspace or cluster.
type Variable struct {
	Name      string    `json:"name"`
	Value     string    `json:"value"`
	UpdatedAt time.Time `json:"updated_at"`
}

// MountOut describes one active workspace mount on a volume.
type MountOut struct {
	WorkspaceID   string `json:"workspace_id"`
	WorkspaceName string `json:"workspace_name"`
	MountPath     string `json:"mount_path"`
	SubPath       string `json:"sub_path,omitempty"`
	ReadOnly      bool   `json:"read_only"`
}

// ShareOut describes a cross-team volume share.
type ShareOut struct {
	TeamID   uuid.UUID `json:"team_id"`
	TeamName string    `json:"team_name"`
	Access   string    `json:"access"`
}

// Volume describes a persistent volume.
type Volume struct {
	ID            string     `json:"id"`
	TeamID        uuid.UUID  `json:"team_id"`
	TeamName      string     `json:"team_name"`
	Personal      bool       `json:"personal"`
	CreatedBy     *uuid.UUID `json:"created_by"`
	Name          string     `json:"name"`
	SizeMB        int64      `json:"size_mb"`
	CapacityMB    *int64     `json:"capacity_mb"`
	Class         string     `json:"class"`
	Shared        bool       `json:"shared"`
	External      bool       `json:"external"`
	ExternalClaim string     `json:"external_claim,omitempty"`
	Phase         string     `json:"phase"`
	Archive       *string    `json:"archive"`
	ArchivedMB    *int64     `json:"archived_mb"`
	ArchivedAt    *time.Time `json:"archived_at"`
	StatusCode    string     `json:"status_code"`
	StatusMessage string     `json:"status_message"`
	Mounts        []MountOut `json:"mounts"`
	AutoDelete    bool       `json:"auto_delete"`
	WorkerID      *uuid.UUID `json:"worker_id"`
	CreatedAt     time.Time  `json:"created_at"`
	LastUsedAt    time.Time  `json:"last_used_at"`
	Managed       *Manager   `json:"managed"`
	Shares        []ShareOut `json:"shares"`
}

// VolumeCreate creates a persistent volume.
type VolumeCreate struct {
	Name          string     `json:"name"`
	SizeMB        int64      `json:"size_mb,omitempty"`
	Class         string     `json:"class,omitempty"`
	Shared        bool       `json:"shared,omitempty"`
	TeamID        *uuid.UUID `json:"team_id,omitempty"`
	WorkerID      *uuid.UUID `json:"worker_id,omitempty"`
	ExternalClaim string     `json:"external_claim,omitempty"`
}

// VolumeUpdate resizes or renames a volume.
type VolumeUpdate struct {
	Name   *string `json:"name,omitempty"`
	SizeMB *int64  `json:"size_mb,omitempty"`
}

// VolumeClone clones an existing volume.
type VolumeClone struct {
	Name   string `json:"name"`
	SizeMB *int64 `json:"size_mb,omitempty"`
	Shared *bool  `json:"shared,omitempty"`
}

// ClusterNode summarizes one node of a multi-node workspace cluster.
type ClusterNode struct {
	WorkspaceID   string `json:"workspace_id"`
	Rank          int32  `json:"rank"`
	Name          string `json:"name"`
	Phase         string `json:"phase"`
	StatusMessage string `json:"status_message"`
}

// Cluster describes a gang-scheduled multi-node workspace cluster.
type Cluster struct {
	ID           string        `json:"id"`
	TeamID       uuid.UUID     `json:"team_id"`
	TeamName     string        `json:"team_name"`
	Personal     bool          `json:"personal"`
	CreatedBy    *uuid.UUID    `json:"created_by"`
	Name         string        `json:"name"`
	WorkerID     uuid.UUID     `json:"worker_id"`
	Desired      string        `json:"desired"`
	Phase        string        `json:"phase"`
	StopReason   string        `json:"stop_reason"`
	Description  string        `json:"description"`
	IdleTimeoutS int32         `json:"idle_timeout_s"`
	CPUm         int32         `json:"cpu_m"`
	MemoryMB     int32         `json:"memory_mb"`
	GPU          int32         `json:"gpu"`
	Accelerator  string        `json:"accelerator"`
	ShmMB        int32         `json:"shm_mb"`
	AutoUpgrade  bool          `json:"auto_upgrade"`
	CreatedAt    time.Time     `json:"created_at"`
	StartedAt    *time.Time    `json:"started_at"`
	Mounts       []Mount       `json:"mounts"`
	Nodes        []ClusterNode `json:"nodes"`
}

// ClusterCreate creates a multi-node cluster.
type ClusterCreate struct {
	Name         string         `json:"name"`
	Description  string         `json:"description,omitempty"`
	TemplateID   uuid.UUID      `json:"template_id"`
	Size         int64          `json:"size"`
	CPUm         *int64         `json:"cpu_m,omitempty"`
	MemoryMB     *int64         `json:"memory_mb,omitempty"`
	GPU          *int64         `json:"gpu,omitempty"`
	Accelerator  string         `json:"accelerator,omitempty"`
	ShmMB        *int64         `json:"shm_mb,omitempty"`
	StorageMB    *int64         `json:"storage_mb,omitempty"`
	VolumeClass  string         `json:"volume_class,omitempty"`
	AutoUpgrade  *bool          `json:"auto_upgrade,omitempty"`
	IdleTimeoutS *int64         `json:"idle_timeout_s,omitempty"`
	Mounts       []Mount        `json:"mounts,omitempty"`
	Extensions   map[string]any `json:"extensions,omitempty"`
	Start        *bool          `json:"start,omitempty"`
	TeamID       *uuid.UUID     `json:"team_id,omitempty"`
	WorkerID     *uuid.UUID     `json:"worker_id,omitempty"`
}

// ClusterUpdate updates or scales a cluster.
type ClusterUpdate struct {
	Name         *string  `json:"name,omitempty"`
	Description  *string  `json:"description,omitempty"`
	Size         *int64   `json:"size,omitempty"`
	CPUm         *int64   `json:"cpu_m,omitempty"`
	MemoryMB     *int64   `json:"memory_mb,omitempty"`
	GPU          *int64   `json:"gpu,omitempty"`
	Accelerator  *string  `json:"accelerator,omitempty"`
	ShmMB        *int64   `json:"shm_mb,omitempty"`
	IdleTimeoutS *int64   `json:"idle_timeout_s,omitempty"`
	AutoUpgrade  *bool    `json:"auto_upgrade,omitempty"`
	Mounts       *[]Mount `json:"mounts,omitempty"`
}

// Revision describes a template revision.
type Revision struct {
	Number       int32          `json:"number"`
	Status       string         `json:"status"`
	Source       string         `json:"source"`
	Spec         map[string]any `json:"spec"`
	AuthorID     *uuid.UUID     `json:"author_id"`
	AuthorName   *string        `json:"author_name"`
	SubmittedAt  *time.Time     `json:"submitted_at"`
	ReviewerID   *uuid.UUID     `json:"reviewer_id"`
	ReviewerName *string        `json:"reviewer_name"`
	ReviewedAt   *time.Time     `json:"reviewed_at"`
	ReviewNote   string         `json:"review_note"`
	CreatedAt    time.Time      `json:"created_at"`
	UpdatedAt    time.Time      `json:"updated_at"`
}

// Template describes a workspace template.
type Template struct {
	ID         uuid.UUID  `json:"id"`
	TeamID     *uuid.UUID `json:"team_id"`
	TeamName   string     `json:"team_name"`
	Name       string     `json:"name"`
	Visibility string     `json:"visibility"`
	Enabled    bool       `json:"enabled"`
	CreatedBy  *uuid.UUID `json:"created_by"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
	Published  *Revision  `json:"published,omitempty"`
	Open       *Revision  `json:"open,omitempty"`
	Writable   bool       `json:"writable"`
}

// TemplateCreate creates a template from YAML/JSON source.
type TemplateCreate struct {
	TeamID *uuid.UUID `json:"team_id,omitempty"`
	Global bool       `json:"global,omitempty"`
	Source string     `json:"source"`
	Submit bool       `json:"submit,omitempty"`
}

// TemplateUpdate changes visibility or enabled status of a template.
type TemplateUpdate struct {
	Visibility *string `json:"visibility,omitempty"`
	Enabled    *bool   `json:"enabled,omitempty"`
}

// TemplateProblem describes one error or warning in template source.
type TemplateProblem struct {
	Severity string `json:"severity"`
	Path     string `json:"path"`
	Message  string `json:"message"`
	Line     int    `json:"line"`
}

// CheckOut is the result of validating template source.
type CheckOut struct {
	Spec     map[string]any    `json:"spec,omitempty"`
	Problems []TemplateProblem `json:"problems"`
}

// Quota holds resource limits or usage figures.
type Quota struct {
	Workspaces int64            `json:"workspaces"`
	CPUm       int64            `json:"cpu_m"`
	MemoryMB   int64            `json:"memory_mb"`
	GPU        int64            `json:"gpu"`
	Devices    map[string]int64 `json:"devices,omitempty"`
	StorageMB  int64            `json:"storage_mb"`
}

// TeamUsage pairs current consumption with limits.
type TeamUsage struct {
	Used  Quota `json:"used"`
	Quota Quota `json:"quota"`
}

// TeamCredit summarizes a team's billing state.
type TeamCredit struct {
	Balance         float64    `json:"balance"`
	ExpiringCredits float64    `json:"expiring_credits"`
	NextExpiresAt   *time.Time `json:"next_expires_at"`
	Mode            string     `json:"mode"`
	State           string     `json:"state"`
}

// Team summarizes a team.
type Team struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Personal    bool      `json:"personal"`
	MyRole      *string   `json:"my_role"`
	Members     int64     `json:"members"`
	CreatedAt   time.Time `json:"created_at"`
}

// QuotaOverride describes an active temporary quota override on a team.
type QuotaOverride struct {
	ID            uuid.UUID `json:"id"`
	Quota         *Quota    `json:"quota"`
	MaxOwnedTeams *int      `json:"max_owned_teams"`
	Note          string    `json:"note"`
	StartsAt      time.Time `json:"starts_at"`
	ExpiresAt     time.Time `json:"expires_at"`
	CreatedByName string    `json:"created_by_name"`
	CreatedAt     time.Time `json:"created_at"`
}

// CreditExpiry sets an optional expiration via relative duration or explicit timestamp.
type CreditExpiry struct {
	ExpiresIn string     `json:"expires_in,omitempty"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
}

// QuotaOverrideInput sets or replaces a temporary quota override on a team.
type QuotaOverrideInput struct {
	Quota         *Quota `json:"quota,omitempty"`
	MaxOwnedTeams *int   `json:"max_owned_teams,omitempty"`
	Note          string `json:"note,omitempty"`
	CreditExpiry
}

// PlanCreditSchedule describes a recurring cron credit grant rule owned by a plan.
type PlanCreditSchedule struct {
	ID               uuid.UUID  `json:"id"`
	Name             string     `json:"name"`
	Description      string     `json:"description"`
	Enabled          bool       `json:"enabled"`
	CronExpr         string     `json:"cron_expr"`
	Timezone         string     `json:"timezone"`
	Credits          float64    `json:"credits"`
	ValiditySpec     string     `json:"validity_spec"`
	Note             string     `json:"note"`
	NextRunAt        *time.Time `json:"next_run_at"`
	LastSlotAt       *time.Time `json:"last_slot_at"`
	LastRunAt        *time.Time `json:"last_run_at"`
	LastGrantedTeams int32      `json:"last_granted_teams"`
	LastError        string     `json:"last_error"`
	CreatedAt        time.Time  `json:"created_at"`
	UpdatedAt        time.Time  `json:"updated_at"`
}

// PlanCreditScheduleInput defines a recurring cron credit grant rule on a plan.
type PlanCreditScheduleInput struct {
	ID           *uuid.UUID `json:"id,omitempty"`
	Name         string     `json:"name"`
	Description  string     `json:"description,omitempty"`
	Enabled      *bool      `json:"enabled,omitempty"`
	CronExpr     string     `json:"cron_expr"`
	Timezone     string     `json:"timezone,omitempty"`
	Credits      float64    `json:"credits"`
	ValiditySpec string     `json:"validity_spec,omitempty"`
	Note         string     `json:"note,omitempty"`
}

// PlanPolicy holds periodic allowances and spending limits on a plan.
type PlanPolicy struct {
	Allowances []struct {
		Period  string  `json:"period"`
		Credits float64 `json:"credits"`
	} `json:"allowances"`
	Limits []struct {
		Period  string  `json:"period"`
		Credits float64 `json:"credits"`
	} `json:"limits"`
}

// Plan describes a billing plan preset.
type Plan struct {
	ID              uuid.UUID            `json:"id"`
	Name            string               `json:"name"`
	Description     string               `json:"description"`
	Quota           *Quota               `json:"quota"`
	CreditPolicy    *PlanPolicy          `json:"credit_policy"`
	MaxOwnedTeams   *int                 `json:"max_owned_teams"`
	DefaultFor      string               `json:"default_for"`
	Teams           int64                `json:"teams"`
	CreditSchedules []PlanCreditSchedule `json:"credit_schedules"`
	CreatedAt       time.Time            `json:"created_at"`
}

// PlanInput creates or updates a billing plan.
type PlanInput struct {
	Name            string                    `json:"name"`
	Description     string                    `json:"description,omitempty"`
	Quota           *Quota                    `json:"quota,omitempty"`
	CreditPolicy    *PlanPolicy               `json:"credit_policy,omitempty"`
	MaxOwnedTeams   *int                      `json:"max_owned_teams,omitempty"`
	DefaultFor      string                    `json:"default_for,omitempty"`
	CreditSchedules []PlanCreditScheduleInput `json:"credit_schedules,omitempty"`
}

// PlanRef identifies a plan assigned to or inherited by a team.
type PlanRef struct {
	ID      uuid.UUID `json:"id"`
	Name    string    `json:"name"`
	Default bool      `json:"default"`
}

// PlanOverride describes an active temporary plan override on a team.
type PlanOverride struct {
	ID            uuid.UUID `json:"id"`
	PlanID        uuid.UUID `json:"plan_id"`
	PlanName      string    `json:"plan_name"`
	Note          string    `json:"note"`
	StartsAt      time.Time `json:"starts_at"`
	ExpiresAt     time.Time `json:"expires_at"`
	CreatedByName string    `json:"created_by_name"`
	CreatedAt     time.Time `json:"created_at"`
}

// AssignPlanInput assigns a permanent or temporary plan to a team.
type AssignPlanInput struct {
	PlanID *uuid.UUID `json:"plan_id"`
	Note   string     `json:"note,omitempty"`
	CreditExpiry
}

// CreditSchedulePreview holds upcoming run times of a cron expression.
type CreditSchedulePreview struct {
	CronExpr string      `json:"cron_expr"`
	Timezone string      `json:"timezone"`
	NextRuns []time.Time `json:"next_runs"`
}

// TeamDetail includes quota, usage and credit details of a team.
type TeamDetail struct {
	Team
	Usage         TeamUsage            `json:"usage"`
	BaselineQuota Quota                `json:"baseline_quota"`
	QuotaSource   string               `json:"quota_source"`
	QuotaOverride *QuotaOverride       `json:"quota_override"`
	Credit        TeamCredit           `json:"credit"`
	CustomQuota   bool                 `json:"custom_quota"`
	Plan          *PlanRef             `json:"plan"`
	BaselinePlan  *PlanRef             `json:"baseline_plan"`
	PlanOverride  *PlanOverride        `json:"plan_override"`
	PlanSchedules []PlanCreditSchedule `json:"plan_schedules"`
}

// Member describes a member of a team.
type Member struct {
	UserID      uuid.UUID `json:"user_id"`
	Username    string    `json:"username"`
	DisplayName string    `json:"display_name"`
	Email       *string   `json:"email"`
	Role        string    `json:"role"`
	Since       time.Time `json:"since"`
	Used        Quota     `json:"used"`
}

// LedgerEntry is one billing ledger entry of a team.
type LedgerEntry struct {
	ID        int64              `json:"id"`
	At        time.Time          `json:"at"`
	Kind      string             `json:"kind"`
	Credits   float64            `json:"credits"`
	Note      string             `json:"note"`
	Detail    map[string]float64 `json:"detail"`
	ActorName string             `json:"actor_name"`
	ExpiresAt *time.Time         `json:"expires_at"`
	Remaining *float64           `json:"remaining"`
}

// Location describes a worker available for workspace/volume placement.
type Location struct {
	ID             uuid.UUID        `json:"id"`
	Name           string           `json:"name"`
	Title          string           `json:"title"`
	Online         bool             `json:"online"`
	Accelerators   map[string]int64 `json:"accelerators"`
	StorageClasses []string         `json:"storage_classes"`
}

// Worker describes a registered cluster worker.
type Worker struct {
	ID                uuid.UUID `json:"id"`
	Name              string    `json:"name"`
	Title             string    `json:"title"`
	State             string    `json:"state"`
	MaintenanceReason string    `json:"maintenance_reason"`
	Weight            int32     `json:"weight"`
	TokenPrefix       string    `json:"token_prefix"`
	Bootstrapped      bool      `json:"bootstrapped"`
	Domain            string    `json:"domain"`
	Scheme            string    `json:"scheme"`
	AgentVersion      string    `json:"agent_version"`
	Online            bool      `json:"online"`
	Workspaces        int64     `json:"workspaces"`
	Running           int64     `json:"running"`
	Volumes           int64     `json:"volumes"`
	Shortfall         string    `json:"shortfall"`
	CreatedAt         time.Time `json:"created_at"`
	Allocated         struct {
		CPUm     int64 `json:"cpu_m"`
		MemoryMB int64 `json:"memory_mb"`
	} `json:"allocated"`
	Allocatable struct {
		CPUm     int64 `json:"cpu_m"`
		MemoryMB int64 `json:"memory_mb"`
	} `json:"allocatable"`
	Inventory struct {
		CPUm           int64            `json:"cpu_m"`
		MemoryMB       int64            `json:"memory_mb"`
		Accelerators   map[string]int64 `json:"accelerators"`
		StorageClasses []string         `json:"storage_classes"`
		RuntimeClasses []string         `json:"runtime_classes"`
	} `json:"inventory"`
}

// WorkerCreated includes the enrollment token shown once.
type WorkerCreated struct {
	Worker
	Token string `json:"token"`
}

// WorkerLog is a recent log entry emitted by a worker's agent.
type WorkerLog struct {
	At       time.Time      `json:"at"`
	Instance string         `json:"instance"`
	Level    string         `json:"level"`
	Message  string         `json:"message"`
	Attrs    map[string]any `json:"attrs"`
}

// SettingsSection describes a runtime settings section.
type SettingsSection struct {
	Name       string         `json:"name"`
	Title      string         `json:"title"`
	JSONSchema map[string]any `json:"json_schema"`
	Value      map[string]any `json:"value"`
	Problem    string         `json:"problem,omitempty"`
	Overridden []string       `json:"overridden"`
}

// Plugin describes a compiled-in plugin.
type Plugin struct {
	Name        string   `json:"name"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Requires    []string `json:"requires"`
	Enabled     bool     `json:"enabled"`
	Active      bool     `json:"active"`
	Settings    []string `json:"settings"`
	Permissions []string `json:"permissions"`
}

// Job describes a background job execution.
type Job struct {
	ID            int64          `json:"id"`
	Kind          string         `json:"kind"`
	Payload       map[string]any `json:"payload"`
	Key           *string        `json:"key"`
	Status        string         `json:"status"`
	Attempts      int32          `json:"attempts"`
	MaxAttempts   int32          `json:"max_attempts"`
	RunAt         time.Time      `json:"run_at"`
	Worker        string         `json:"worker"`
	Error         string         `json:"error"`
	Result        any            `json:"result"`
	CreatedByName string         `json:"created_by_name"`
	CreatedAt     time.Time      `json:"created_at"`
	StartedAt     *time.Time     `json:"started_at"`
	FinishedAt    *time.Time     `json:"finished_at"`
}

// JobKind describes a registered background job kind and schedule.
type JobKind struct {
	Name        string `json:"name"`
	Manual      bool   `json:"manual"`
	MaxAttempts int    `json:"max_attempts"`
	TimeoutS    int64  `json:"timeout_s"`
	Schedule    *struct {
		IntervalS int64     `json:"interval_s"`
		Default   int64     `json:"default_interval_s"`
		Enabled   bool      `json:"enabled"`
		NextRunAt time.Time `json:"next_run_at"`
		LastJobID *int64    `json:"last_job_id"`
	} `json:"schedule"`
}

// Backup describes a database backup run.
type Backup struct {
	ID         int64      `json:"id"`
	Key        string     `json:"key"`
	Status     string     `json:"status"`
	SizeBytes  int64      `json:"size_bytes"`
	Error      string     `json:"error"`
	StartedBy  string     `json:"started_by"`
	StartedAt  time.Time  `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at"`
}

// AuditLog is one entry in the platform audit trail.
type AuditLog struct {
	ID               int64          `json:"id"`
	At               time.Time      `json:"at"`
	ActorID          *uuid.UUID     `json:"actor_id"`
	ActorName        string         `json:"actor_name"`
	ImpersonatorID   *uuid.UUID     `json:"impersonator_id"`
	ImpersonatorName string         `json:"impersonator_name"`
	Action           string         `json:"action"`
	Target           string         `json:"target"`
	IP               string         `json:"ip"`
	Detail           map[string]any `json:"detail"`
}

// NodeUsage reports live Kubernetes node usage on a worker.
type NodeUsage struct {
	Worker              string    `json:"worker"`
	WorkerTitle         string    `json:"worker_title"`
	Name                string    `json:"name"`
	CPUm                int64     `json:"cpu_m"`
	MemoryMB            int64     `json:"memory_mb"`
	AllocatableCPUm     int64     `json:"allocatable_cpu_m"`
	AllocatableMemoryMB int64     `json:"allocatable_memory_mb"`
	At                  time.Time `json:"at"`
}

// WorkspaceUsage reports top workspace resource usage across workers.
type WorkspaceUsage struct {
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	TeamID        string    `json:"team_id"`
	TeamName      string    `json:"team_name"`
	Worker        string    `json:"worker"`
	CPUm          int64     `json:"cpu_m"`
	MemoryMB      int64     `json:"memory_mb"`
	LimitCPUm     int64     `json:"limit_cpu_m"`
	LimitMemoryMB int64     `json:"limit_memory_mb"`
	RxBps         int64     `json:"rx_bps"`
	TxBps         int64     `json:"tx_bps"`
	At            time.Time `json:"at"`
}

// VolumeUsage reports volume capacity utilization.
type VolumeUsage struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	TeamID     string    `json:"team_id"`
	TeamName   string    `json:"team_name"`
	Worker     string    `json:"worker"`
	UsedMB     int64     `json:"used_mb"`
	CapacityMB int64     `json:"capacity_mb"`
	At         time.Time `json:"at"`
}

// FileEntry is one entry returned by a workspace sidecar directory listing.
type FileEntry struct {
	Error    string    `json:"error,omitempty"`
	Name     string    `json:"name"`
	Path     string    `json:"path"`
	Dir      bool      `json:"dir"`
	Size     int64     `json:"size"`
	Modified time.Time `json:"modified"`
}

// FileListing is a directory listing inside a workspace volume.
type FileListing struct {
	Path    string      `json:"path"`
	Parent  string      `json:"parent"`
	Entries []FileEntry `json:"entries"`
}

// TaskState summarizes one startup/provisioning task of a workspace.
type TaskState struct {
	Name     string `json:"name"`
	State    string `json:"state"`
	ExitCode *int   `json:"exit_code"`
	Log      string `json:"log"`
	Root     bool   `json:"root,omitempty"`
}

// TaskLog holds full or tailed output of a single workspace task.
type TaskLog struct {
	Name      string `json:"name"`
	State     string `json:"state"`
	ExitCode  *int   `json:"exit_code"`
	Log       string `json:"log"`
	Truncated bool   `json:"truncated"`
	Root      bool   `json:"root,omitempty"`
}
