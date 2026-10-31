package config

import (
	"net/netip"
	"time"
)

// Defaults live in the jsonschema tags: the generated schema publishes them and the loader fills them in from it.
type PlatformConfig struct {
	Server        ServerConfig        `mapstructure:"server"`
	Auth          AuthConfig          `mapstructure:"auth"`
	Controller    ControllerConfig    `mapstructure:"controller"`
	DB            DBConfig            `mapstructure:"db"`
	Crypto        CryptoConfig        `mapstructure:"crypto"`
	Observability ObservabilityConfig `mapstructure:"observability"`
	Plugins       []PluginConfig      `mapstructure:"plugins"`
}

// ServerConfig is the API listener; its timeouts also apply to the /metrics, /healthz, and /readyz listener.
type ServerConfig struct {
	Listen            string        `mapstructure:"listen" jsonschema:"minLength=1,default=:8080"`
	ReadHeaderTimeout time.Duration `mapstructure:"readHeaderTimeout" jsonschema:"default=10s" jsonschema_description:"Time limit for reading a request's headers; must be positive."`
	IdleTimeout       time.Duration `mapstructure:"idleTimeout" jsonschema:"default=120s" jsonschema_description:"How long an idle keep-alive connection stays open; must be positive."`
	ShutdownTimeout   time.Duration `mapstructure:"shutdownTimeout" jsonschema:"default=30s" jsonschema_description:"On SIGTERM or SIGINT, how long active requests may finish before their connections are closed; must be positive."`
}

type AuthConfig struct {
	TrustedProxies     []netip.Prefix     `mapstructure:"trustedProxies" jsonschema_description:"Peer CIDRs whose forwarded headers of the trustedProxyHeader family decide the request host and client address; empty (the default) trusts only Host or :authority and the connection's peer."`
	TrustedProxyHeader TrustedProxyHeader `mapstructure:"trustedProxyHeader" jsonschema:"default=x-forwarded" jsonschema_description:"Header family that the trusted proxies set: x-forwarded (X-Forwarded-Host and X-Forwarded-For) or forwarded (Forwarded). The other family is ignored, because a proxy passes a client's headers of the family it does not write through unchanged."`
}

type ControllerConfig struct {
	GlobalLease GlobalLeaseConfig `mapstructure:"globalLease"`
}

// GlobalLeaseConfig is the lease of the controller replica that runs the global jobs.
type GlobalLeaseConfig struct {
	TTL           time.Duration `mapstructure:"ttl" jsonschema:"default=15s" jsonschema_description:"How long the lease stays valid after a renewal; a standby replica takes over at most this long after the holder stops renewing."`
	RenewInterval time.Duration `mapstructure:"renewInterval" jsonschema:"default=5s" jsonschema_description:"How often the holder renews and a standby retries; must be positive and shorter than ttl."`
}

type DBConfig struct {
	DSN         string              `mapstructure:"dsn" jsonschema_extras:"x-idekube-secret=true"`
	ListenDSN   string              `mapstructure:"listenDsn" jsonschema_extras:"x-idekube-secret=true" jsonschema_description:"Direct connection for LISTEN/NOTIFY, for when dsn goes through a transaction-mode connection pooler such as PgBouncer; empty uses dsn."`
	Session     DBSessionConfig     `mapstructure:"session"`
	Listener    DBListenerConfig    `mapstructure:"listener"`
	Migration   DBMigrationConfig   `mapstructure:"migration"`
	Outbox      DBOutboxConfig      `mapstructure:"outbox"`
	Idempotency DBIdempotencyConfig `mapstructure:"idempotency"`
	Identity    DBIdentityConfig    `mapstructure:"identity"`
	Recovery    DBRecoveryConfig    `mapstructure:"recovery"`
}

type DBSessionConfig struct {
	IdleInTransactionSessionTimeout time.Duration `mapstructure:"idleInTransactionSessionTimeout" jsonschema:"default=60s"`
	StatementTimeout                time.Duration `mapstructure:"statementTimeout" jsonschema:"default=30s"`
	LockTimeout                     time.Duration `mapstructure:"lockTimeout" jsonschema:"default=10s"`
	WritebackLockTimeout            time.Duration `mapstructure:"writebackLockTimeout" jsonschema:"default=2s"`
}

// DBListenerConfig is the outbox wake-up connection on listenDsn.
type DBListenerConfig struct {
	ReconnectMinBackoff time.Duration `mapstructure:"reconnectMinBackoff" jsonschema:"default=1s" jsonschema_description:"First wait before reconnecting a lost listen connection; doubles up to reconnectMaxBackoff."`
	ReconnectMaxBackoff time.Duration `mapstructure:"reconnectMaxBackoff" jsonschema:"default=30s"`
	PingInterval        time.Duration `mapstructure:"pingInterval" jsonschema:"default=30s" jsonschema_description:"How long a silent listen connection goes unchecked."`
}

type DBMigrationConfig struct {
	StatementTimeout time.Duration `mapstructure:"statementTimeout" jsonschema:"default=10m"`
	Auto             bool          `mapstructure:"auto" jsonschema:"default=true"`
}

type DBOutboxConfig struct {
	CleanupInterval  time.Duration `mapstructure:"cleanupInterval" jsonschema:"default=5m"`
	CleanupBatchSize int           `mapstructure:"cleanupBatchSize" jsonschema:"minimum=1,default=1000"`
	RetentionFloor   time.Duration `mapstructure:"retentionFloor" jsonschema:"default=15m"`
	BatchSize        int           `mapstructure:"batchSize" jsonschema:"minimum=1,default=200"`
	SampleInterval   time.Duration `mapstructure:"sampleInterval" jsonschema:"default=30s" jsonschema_description:"How often the global lease holder refreshes the outbox gauges (rows, ages, consumer lag, commit watermark)."`
}

type DBIdempotencyConfig struct {
	TTL           time.Duration `mapstructure:"ttl" jsonschema:"default=24h"`
	PurgeInterval time.Duration `mapstructure:"purgeInterval" jsonschema:"default=1h" jsonschema_description:"How often the global lease holder deletes expired Idempotency-Key records."`
}

type DBIdentityConfig struct {
	HeartbeatInterval time.Duration `mapstructure:"heartbeatInterval" jsonschema:"default=30s"`
}

type DBRecoveryConfig struct {
	DeletionGrace time.Duration `mapstructure:"deletionGrace" jsonschema:"default=72h"`
	ReapplyWindow time.Duration `mapstructure:"reapplyWindow" jsonschema:"default=1h"`
}

type CryptoConfig struct {
	DEKCacheTTL time.Duration `mapstructure:"dekCacheTTL" jsonschema:"default=1h" jsonschema_description:"How long an unwrapped data key stays in memory; it bounds how long reads keep working while the KeyProvider is unavailable. 0 disables the cache."`
}

type ObservabilityConfig struct {
	Logging LoggingConfig `mapstructure:"logging"`
	Metrics MetricsConfig `mapstructure:"metrics"`
	Tracing TracingConfig `mapstructure:"tracing"`
	Health  HealthConfig  `mapstructure:"health"`
	Audit   AuditConfig   `mapstructure:"audit"`
}

type LoggingConfig struct {
	Level  LogLevel  `mapstructure:"level" jsonschema:"default=info"`
	Format LogFormat `mapstructure:"format" jsonschema:"default=json"`
}

type MetricsConfig struct {
	Listen                string `mapstructure:"listen" jsonschema:"minLength=1,default=:9090"`
	HighCardinalityLabels bool   `mapstructure:"highCardinalityLabels" jsonschema:"default=false"`
}

// Tracing stays off by default because enabling it exports telemetry to a remote collector.
type TracingConfig struct {
	Enabled      bool    `mapstructure:"enabled" jsonschema:"default=false"`
	OTLPEndpoint string  `mapstructure:"otlpEndpoint" jsonschema:"default=otel-collector:4317"`
	SampleRatio  float64 `mapstructure:"sampleRatio" jsonschema:"minimum=0,maximum=1,default=0.1"`
}

type HealthConfig struct {
	CheckTimeout time.Duration `mapstructure:"checkTimeout" jsonschema:"default=2s" jsonschema_description:"Time limit of each liveness and readiness check; a check that exceeds it fails."`
}

type AuditConfig struct {
	RetentionDays int                   `mapstructure:"retentionDays" jsonschema:"minimum=1,default=365"`
	LocalFile     AuditLocalFileConfig  `mapstructure:"localFile"`
	Dispatcher    AuditDispatcherConfig `mapstructure:"dispatcher"`
	Sinks         []AuditSinkConfig     `mapstructure:"sinks" jsonschema_description:"External audit sinks; each receives every audit event at least once through its own outbox cursor. Removing or renaming a sink leaves its cursor behind until it is unregistered."`
}

type AuditLocalFileConfig struct {
	Dir                    string        `mapstructure:"dir" jsonschema:"minLength=1,default=/var/lib/idekube/audit"`
	QueueSize              int           `mapstructure:"queueSize" jsonschema:"minimum=1,default=1024" jsonschema_description:"Appends waiting for the writer; an append that finds the queue full fails like a write failure."`
	AppendTimeout          time.Duration `mapstructure:"appendTimeout" jsonschema:"default=5s" jsonschema_description:"How long an append waits for its fsync; an append that times out fails like a write failure, and an already committed transaction keeps its result. Must be positive."`
	FsyncWindow            time.Duration `mapstructure:"fsyncWindow" jsonschema:"default=10ms"`
	MaxFileSize            ByteSize      `mapstructure:"maxFileSize" jsonschema:"default=100MiB"`
	MaxFileAge             time.Duration `mapstructure:"maxFileAge" jsonschema:"default=24h"`
	Retention              time.Duration `mapstructure:"retention" jsonschema:"default=168h"`
	MaxTotalSize           ByteSize      `mapstructure:"maxTotalSize" jsonschema:"default=2GiB"`
	UnhealthyAfterFailures int           `mapstructure:"unhealthyAfterFailures" jsonschema:"minimum=1,default=3"`
	DiskUsageAlertRatio    float64       `mapstructure:"diskUsageAlertRatio" jsonschema:"minimum=0,maximum=1,default=0.8"`
}

type AuditDispatcherConfig struct {
	BatchSize   int           `mapstructure:"batchSize" jsonschema:"minimum=1,default=200" jsonschema_description:"Outbox rows read per round by the dispatcher and by each sink."`
	Interval    time.Duration `mapstructure:"interval" jsonschema:"default=1s" jsonschema_description:"Polling period when no outbox wake-up arrives, and the first retry backoff; must be positive."`
	MaxAttempts int           `mapstructure:"maxAttempts" jsonschema:"minimum=0,default=0" jsonschema_description:"Deliveries of one batch to an external sink before the sink skips it; 0 retries until delivered (at least once)."`
}

type AuditSinkConfig struct {
	Name    string         `mapstructure:"name" jsonschema:"required,pattern=^[A-Za-z0-9][A-Za-z0-9._-]*$" jsonschema_description:"Unique sink name; the sink's outbox cursor is audit.sink. followed by it."`
	Type    string         `mapstructure:"type" jsonschema:"required,minLength=1" jsonschema_description:"Builtin audit.sink.v1 implementation, for example stdout."`
	Enabled bool           `mapstructure:"enabled" jsonschema:"default=true"`
	Config  map[string]any `mapstructure:"config" jsonschema_description:"Sink-specific settings, validated against the JSON Schema the sink publishes."`
}

type PluginConfig struct {
	Name           string               `mapstructure:"name" jsonschema:"required,minLength=1"`
	Type           string               `mapstructure:"type" jsonschema_description:"Builtin implementation name; defaults to name."`
	ExtensionPoint string               `mapstructure:"extensionPoint" jsonschema:"required,minLength=1"`
	Mode           PluginMode           `mapstructure:"mode" jsonschema:"required"`
	Enabled        bool                 `mapstructure:"enabled" jsonschema:"default=true"`
	Required       bool                 `mapstructure:"required" jsonschema:"default=false"`
	Timeout        time.Duration        `mapstructure:"timeout" jsonschema_description:"Per-call deadline; unset uses the extension point default."`
	External       ExternalPluginConfig `mapstructure:"external"`
	Config         map[string]any       `mapstructure:"config" jsonschema_description:"Plugin-specific settings, validated against the JSON Schema the plugin publishes."`
}

type ExternalPluginConfig struct {
	Command        []string        `mapstructure:"command" jsonschema:"minItems=1"`
	Endpoint       string          `mapstructure:"endpoint"`
	TLS            PluginTLSConfig `mapstructure:"tls"`
	StartupTimeout time.Duration   `mapstructure:"startupTimeout"`
}

type PluginTLSConfig struct {
	CAFile   string `mapstructure:"caFile"`
	CertFile string `mapstructure:"certFile"`
	KeyFile  string `mapstructure:"keyFile"`
}

type LogLevel string

const (
	LogLevelDebug LogLevel = "debug"
	LogLevelInfo  LogLevel = "info"
	LogLevelWarn  LogLevel = "warn"
	LogLevelError LogLevel = "error"
)

func (LogLevel) enumValues() []string {
	return []string{string(LogLevelDebug), string(LogLevelInfo), string(LogLevelWarn), string(LogLevelError)}
}

type LogFormat string

const LogFormatJSON LogFormat = "json"

func (LogFormat) enumValues() []string {
	return []string{string(LogFormatJSON)}
}

type TrustedProxyHeader string

const (
	TrustedProxyHeaderXForwarded TrustedProxyHeader = "x-forwarded"
	TrustedProxyHeaderForwarded  TrustedProxyHeader = "forwarded"
)

func (TrustedProxyHeader) enumValues() []string {
	return []string{string(TrustedProxyHeaderXForwarded), string(TrustedProxyHeaderForwarded)}
}

type PluginMode string

const (
	PluginModeBuiltin  PluginMode = "builtin"
	PluginModeExternal PluginMode = "external"
)

func (PluginMode) enumValues() []string {
	return []string{string(PluginModeBuiltin), string(PluginModeExternal)}
}
