package collie

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"math"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	localPluginMaxManifestBytes    = 64 * 1024
	localPluginMaxLogBytes         = 64 * 1024
	localPluginDefaultLogLines     = 120
	localPluginMaxLogLines         = 500
	localPluginStatusTimeout       = 5 * time.Second
	localPluginMaxStatusTimeoutSec = 15
	localPluginStatusMaxTimeout    = localPluginMaxStatusTimeoutSec * time.Second
	localPluginSWRTimeoutThreshold = 2
	localPluginForceRetryBackoff   = 150 * time.Millisecond
	localPluginActionTimeout       = 20 * time.Second
	localPluginLogsTimeout         = 10 * time.Second
	localPluginInstallTimeout      = 120 * time.Second
	localPluginBatchUpdateTimeout  = 5 * time.Minute
	localPluginProbeCacheTTL       = 45 * time.Second
	localPluginPreviewTTL          = 5 * time.Minute
	localPluginProbeConcurrency    = 8
	localPluginSWRProbeConcurrency = 2
	localPluginSelfHealMaxAttempts = 6
	localPluginMaxCmdArgs          = 64
	localPluginMaxCmdArgLen        = 1024
	localPluginMaxWebURLLen        = 2048
	localPluginMaxPackCount        = 32
	localPluginMaxSchemaVersion    = 2
	localPluginBinProbeTimeout     = 3 * time.Second
)

var (
	localPluginIDRe       = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)
	localPluginSemverRe   = regexp.MustCompile(`^v?[0-9]+\.[0-9]+\.[0-9]+([.-][A-Za-z0-9.-]+)?(\+[A-Za-z0-9.-]+)?$`)
	localPluginMinVerRe   = regexp.MustCompile(`^v?[0-9]+\.[0-9]+(\.[0-9]+)?([.-][A-Za-z0-9.-]+)?(\+[A-Za-z0-9.-]+)?$`)
	localPluginVerExtract = regexp.MustCompile(`v?([0-9]+)\.([0-9]+)(?:\.([0-9]+))?`)
	localPluginScopeRe    = regexp.MustCompile(`^[a-z0-9][a-z0-9:_.-]{0,63}$`)
	localPluginFieldKey   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]{0,63}$`)
	localPluginRefRe      = regexp.MustCompile(`^[A-Za-z0-9._/@+-]{1,128}$`)
	localPluginGitAtRe    = regexp.MustCompile(`^[A-Za-z0-9._-]+@[A-Za-z0-9._-]+:[A-Za-z0-9._/@~+-]+$`)
	localPluginReserved   = map[string]bool{
		"peers": true, "feishu": true, "github": true, "webhook": true, "lark": true,
		"install": true, "preview": true, "update": true, "action": true, "config": true, "logs": true,
		"all": true, "default": true, "none": true, "collie": true, "shell": true, "dream": true,
	}
	localPluginIcons = map[string]bool{
		"plug": true, "chat": true, "git": true, "cpu": true, "terminal": true,
	}
	localPluginKinds = map[string]bool{
		"service": true, "provider": true, "bridge": true,
	}
	localPluginFieldTypes = map[string]bool{
		"string": true, "secret": true, "number": true, "boolean": true, "select": true, "string_list": true,
	}
	localPluginSupportedOS = map[string]bool{
		"linux": true, "darwin": true, "windows": true,
	}
	localPluginAccessLevels = map[string]bool{
		"read_only": true, "read_write": true,
	}
	localPluginWriteConfirmations = map[string]bool{
		"owner_only": true, "required": true, "always": true, "none": true,
	}

	// Injectable probes for deterministic compatibility/doctor/update unit tests.
	pluginCurrentVersionFn  = func() string { return version }
	pluginCurrentOSFn       = func() string { return runtime.GOOS }
	pluginLookPathFn        = resolvePluginCommand
	pluginProbeBinVersionFn = probePluginBinVersion
	pluginRunGitReadOnlyFn  = runGitReadOnly

	defaultLocalPluginSelfHealSchedule = []time.Duration{
		15 * time.Second,
		30 * time.Second,
		60 * time.Second,
		5 * time.Minute,
	}

	// Generic secret redaction patterns applied on top of SecretStore.Redact.
	redactPEMRe    = regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?-----END [A-Z0-9 ]*PRIVATE KEY-----`)
	redactBearerRe = regexp.MustCompile(`(?i)\b(authorization\s*[:=]\s*bearer\s+|bearer\s+)([A-Za-z0-9._~+/=-]{8,})`)
	redactKVSecRe  = regexp.MustCompile(`(?i)(\b(?:access_token|refresh_token|api_key|apikey|api_secret|client_secret|app_secret|webhook_secret|signing_secret|secret_key|private_key|password|passwd|token|secret)\s*[:=]\s*["']?)([^\s"',;&\r\n]{4,})(["']?)`)
	redactPrefixRe = regexp.MustCompile(`\b(?:ghp|gho|ghu|ghs|ghr|glpat|xoxb|xoxp|xoxa|sk)-[A-Za-z0-9_-]{8,}\b`)
)

// Typed errors for clean HTTP status code mapping.
type localPluginConflictError struct{ msg string }

func (e *localPluginConflictError) Error() string { return e.msg }

type localPluginNotFoundError struct{ msg string }

func (e *localPluginNotFoundError) Error() string { return e.msg }

type localPluginBadRequestError struct{ msg string }

func (e *localPluginBadRequestError) Error() string { return e.msg }

// ---------------------------------------------------------------- Manifest schema

type LocalPluginPlatformOverride struct {
	StatusCmd  []string             `json:"status_cmd,omitempty"`
	StartCmd   []string             `json:"start_cmd,omitempty"`
	StopCmd    []string             `json:"stop_cmd,omitempty"`
	RestartCmd []string             `json:"restart_cmd,omitempty"`
	Logs       *LocalPluginLogsSpec `json:"logs,omitempty"`
}

type LocalPluginLogsSpec struct {
	Type      string   `json:"type"` // "file" | "cmd"
	Path      string   `json:"path,omitempty"`
	Cmd       []string `json:"cmd,omitempty"`
	TailLines int      `json:"tail_lines,omitempty"`
}

type LocalPluginSelectOpt struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

type LocalPluginField struct {
	Key      string                 `json:"key"`
	Label    string                 `json:"label"`
	Type     string                 `json:"type"` // string | secret | number | boolean | select | string_list
	Default  any                    `json:"default,omitempty"`
	Min      *float64               `json:"min,omitempty"`
	Max      *float64               `json:"max,omitempty"`
	Help     string                 `json:"help,omitempty"`
	Required bool                   `json:"required,omitempty"`
	Target   string                 `json:"target,omitempty"` // "config" (default) | "agent_env"
	Env      string                 `json:"env,omitempty"`    // env var name for secret injection
	Options  []LocalPluginSelectOpt `json:"options,omitempty"`
}

// LocalPluginRequires declares optional host prerequisites (Manifest v2).
type LocalPluginRequires struct {
	OS          []string          `json:"os,omitempty"`
	Bins        []string          `json:"bins,omitempty"`
	MinVersions map[string]string `json:"min_versions,omitempty"`
}

// LocalPluginPermissions declares the plugin's privilege scope (Manifest v2).
type LocalPluginPermissions struct {
	Access            string   `json:"access,omitempty"`             // "read_only" | "read_write"
	HubScopes         []string `json:"hub_scopes,omitempty"`         // scoped hub API permissions
	Network           []string `json:"network,omitempty"`            // expected outbound domains
	WriteConfirmation string   `json:"write_confirmation,omitempty"` // "owner_only" | "required" | "always" | "none"
}

// LocalPluginManifest is the declarative schema loaded from ~/.collie/plugins/<id>/plugin.json.
type LocalPluginManifest struct {
	SchemaVersion     int                                     `json:"schema_version,omitempty"` // 0/1 = v1 (default), 2 = v2
	ID                string                                  `json:"id"`
	Name              string                                  `json:"name"`
	Subtitle          string                                  `json:"subtitle,omitempty"`
	Description       string                                  `json:"description"`
	Kind              string                                  `json:"kind"` // "service" | "provider" | "bridge"
	Version           string                                  `json:"version"`
	MinCollieVersion  string                                  `json:"min_collie_version,omitempty"`
	Icon              string                                  `json:"icon,omitempty"`
	Author            string                                  `json:"author,omitempty"`
	License           string                                  `json:"license,omitempty"`
	Repository        string                                  `json:"repository,omitempty"`
	WebURL            string                                  `json:"web_url,omitempty"`
	Keywords          []string                                `json:"keywords,omitempty"`
	Requires          *LocalPluginRequires                    `json:"requires,omitempty"`
	Permissions       *LocalPluginPermissions                 `json:"permissions,omitempty"`
	Manager           string                                  `json:"manager,omitempty"`
	StatusCmd         []string                                `json:"status_cmd,omitempty"`
	StatusTimeoutSec  int                                     `json:"status_timeout_sec,omitempty"`
	StartCmd          []string                                `json:"start_cmd,omitempty"`
	StopCmd           []string                                `json:"stop_cmd,omitempty"`
	RestartCmd        []string                                `json:"restart_cmd,omitempty"`
	DoctorCmd         []string                                `json:"doctor_cmd,omitempty"`
	Platforms         map[string]*LocalPluginPlatformOverride `json:"platforms,omitempty"`
	Logs              *LocalPluginLogsSpec                    `json:"logs,omitempty"`
	ConfigFile        string                                  `json:"config_file,omitempty"`
	ConfigSchema      []LocalPluginField                      `json:"config_schema,omitempty"`
	ProviderFile      string                                  `json:"provider_file,omitempty"`
	Provider          *CLIProviderSpec                        `json:"provider,omitempty"`
	AgentFile         string                                  `json:"agent_file,omitempty"`
	Agent             *AgentPluginSpec                        `json:"agent,omitempty"`
	QuotaKind         string                                  `json:"quota_kind,omitempty"`
	ContextWindow     int                                     `json:"context_window,omitempty"`
	AutoCompactWindow int                                     `json:"auto_compact_window,omitempty"`
	InstallCmd        []string                                `json:"install_cmd,omitempty"`
	UpdateCmd         []string                                `json:"update_cmd,omitempty"`
	UninstallCmd      []string                                `json:"uninstall_cmd,omitempty"`
}

// LocalPluginMeta is written by Hub to ~/.collie/plugins/<id>/.meta.json.
type LocalPluginMeta struct {
	Managed        bool   `json:"managed"`
	Source         string `json:"source,omitempty"`
	SourceType     string `json:"source_type,omitempty"`
	RepoURL        string `json:"repo_url,omitempty"`
	Ref            string `json:"ref,omitempty"`
	Commit         string `json:"commit,omitempty"`
	Subpath        string `json:"subpath,omitempty"`
	ManifestSHA256 string `json:"manifest_sha256,omitempty"`
	InstalledAt    string `json:"installed_at,omitempty"`
	UpdatedAt      string `json:"updated_at,omitempty"`
	Disabled       bool   `json:"disabled,omitempty"`
}

type localPluginPackManifest struct {
	Plugins []string `json:"plugins"`
}

// ---------------------------------------------------------------- API views & DTOs

type LocalPluginCapabilities struct {
	Start     bool `json:"start"`
	Stop      bool `json:"stop"`
	Restart   bool `json:"restart"`
	Check     bool `json:"check"`
	Logs      bool `json:"logs"`
	Config    bool `json:"config"`
	Update    bool `json:"update"`
	Uninstall bool `json:"uninstall"`
	Toggle    bool `json:"toggle"`
}

type LocalPluginView struct {
	SchemaVersion    int                     `json:"schema_version,omitempty"`
	ID               string                  `json:"id"`
	Name             string                  `json:"name"`
	Subtitle         string                  `json:"subtitle,omitempty"`
	Description      string                  `json:"description"`
	Kind             string                  `json:"kind"`
	Version          string                  `json:"version"`
	MinCollieVersion string                  `json:"min_collie_version,omitempty"`
	Icon             string                  `json:"icon"`
	Author           string                  `json:"author,omitempty"`
	License          string                  `json:"license,omitempty"`
	Repository       string                  `json:"repository,omitempty"`
	WebURL           string                  `json:"web_url,omitempty"`
	WebProxyURL      string                  `json:"web_proxy_url,omitempty"`
	Keywords         []string                `json:"keywords,omitempty"`
	Requires         *LocalPluginRequires    `json:"requires,omitempty"`
	Permissions      *LocalPluginPermissions `json:"permissions,omitempty"`
	Commands         map[string][]string     `json:"commands,omitempty"`
	Enabled          bool                    `json:"enabled"`
	State            string                  `json:"state"` // connected | connecting | disabled | error | unconfigured
	RawState         string                  `json:"raw_state,omitempty"`
	Summary          string                  `json:"summary"`
	Error            string                  `json:"error,omitempty"`
	PID              int                     `json:"pid,omitempty"`
	UptimeSec        int64                   `json:"uptime_sec,omitempty"`
	InstallDir       string                  `json:"install_dir"`
	Source           string                  `json:"source,omitempty"`
	SourceType       string                  `json:"source_type,omitempty"`
	SourceRef        string                  `json:"source_ref,omitempty"`
	SourceCommit     string                  `json:"source_commit,omitempty"`
	SourceSubpath    string                  `json:"source_subpath,omitempty"`
	SourceRepoURL    string                  `json:"source_repo_url,omitempty"`
	Manager          string                  `json:"manager,omitempty"`
	ConfigPath       string                  `json:"config_path,omitempty"`
	LogSource        string                  `json:"log_source,omitempty"`
	ReadOnly         bool                    `json:"readonly,omitempty"`
	LegacySource     string                  `json:"legacy_source,omitempty"`
	DuplicateWarning string                  `json:"duplicate_warning,omitempty"`
	RegisteredForge  bool                    `json:"registered_forge,omitempty"`
	Capabilities     LocalPluginCapabilities `json:"capabilities"`
	ConfigSchema     []LocalPluginField      `json:"config_schema,omitempty"`
	UpdatedAt        string                  `json:"updated_at,omitempty"`
}

type LocalPluginLoadError struct {
	ID    string `json:"id,omitempty"`
	Path  string `json:"path"`
	Error string `json:"error"`
}

type LocalPluginsSummary struct {
	Total   int `json:"total"`
	Running int `json:"running"`
	Stopped int `json:"stopped"`
	Error   int `json:"error"`
}

type LocalPluginsListResponse struct {
	Plugins []LocalPluginView      `json:"plugins"`
	Errors  []LocalPluginLoadError `json:"errors"`
	Summary LocalPluginsSummary    `json:"summary"`
}

type LocalPluginConfigResponse struct {
	Schema     []LocalPluginField `json:"schema"`
	Values     map[string]any     `json:"values"`
	SecretSet  map[string]bool    `json:"secret_set"`
	ConfigPath string             `json:"config_path"`
}

type LocalPluginConfigSaveRequest struct {
	Values       map[string]any    `json:"values"`
	Secrets      map[string]string `json:"secrets"`
	ClearSecrets []string          `json:"clear_secrets"`
	ApplyRestart bool              `json:"apply_restart"`
}

type LocalPluginLogsResponse struct {
	Lines     []string `json:"lines"`
	Source    string   `json:"source"`
	Truncated bool     `json:"truncated"`
	UpdatedAt string   `json:"updated_at"`
}

// LocalPluginCheckItem is one check outcome emitted by compatibility, validate, or doctor.
type LocalPluginCheckItem struct {
	Name    string `json:"name"`
	Status  string `json:"status"` // "ok" | "warn" | "fail"
	Message string `json:"message"`
}

// LocalPluginCompatCheck summarizes version and host prerequisite checks for a manifest.
type LocalPluginCompatCheck struct {
	Compatible    bool                   `json:"compatible"`
	CollieVersion string                 `json:"collie_version,omitempty"`
	OS            string                 `json:"os,omitempty"`
	Checks        []LocalPluginCheckItem `json:"checks,omitempty"`
}

// LocalPluginUpdateDiffChange describes one security-relevant change between old and new plugin.json.
type LocalPluginUpdateDiffChange struct {
	Category string   `json:"category"` // "command_added" | "command_changed" | "command_removed" | "permission_escalated" | "permission_changed" | "web_url_added" | "web_url_changed" | "web_url_removed"
	Field    string   `json:"field"`
	Severity string   `json:"severity"` // "high" | "medium" | "info"
	Summary  string   `json:"summary"`
	Before   []string `json:"before,omitempty"`
	After    []string `json:"after,omitempty"`
}

// LocalPluginUpdateDiff summarizes command and permission diffs between installed and candidate manifests.
type LocalPluginUpdateDiff struct {
	HasChanges           bool                          `json:"has_changes"`
	RequiresConfirmation bool                          `json:"requires_confirmation"`
	Changes              []LocalPluginUpdateDiffChange `json:"changes,omitempty"`
}

type LocalPluginDoctorReport struct {
	ID         string                 `json:"id"`
	Name       string                 `json:"name"`
	Kind       string                 `json:"kind"`
	Version    string                 `json:"version"`
	InstallDir string                 `json:"install_dir,omitempty"`
	ReadOnly   bool                   `json:"readonly,omitempty"`
	Healthy    bool                   `json:"healthy"`
	Checks     []LocalPluginCheckItem `json:"checks"`
}

type LocalPluginDoctorResponse struct {
	CollieVersion string                    `json:"collie_version"`
	OS            string                    `json:"os"`
	Reports       []LocalPluginDoctorReport `json:"reports"`
	Errors        []LocalPluginLoadError    `json:"errors,omitempty"`
	Healthy       bool                      `json:"healthy"`
}

type LocalPluginValidateResult struct {
	Dir           string                 `json:"dir"`
	ManifestPath  string                 `json:"manifest_path"`
	ID            string                 `json:"id,omitempty"`
	Name          string                 `json:"name,omitempty"`
	Kind          string                 `json:"kind,omitempty"`
	Version       string                 `json:"version,omitempty"`
	SchemaVersion int                    `json:"schema_version,omitempty"`
	Valid         bool                   `json:"valid"`
	Strict        bool                   `json:"strict"`
	Checks        []LocalPluginCheckItem `json:"checks"`
}

type LocalPluginPreviewManifest struct {
	SchemaVersion    int                     `json:"schema_version,omitempty"`
	ID               string                  `json:"id"`
	Name             string                  `json:"name"`
	Subtitle         string                  `json:"subtitle,omitempty"`
	Description      string                  `json:"description"`
	Kind             string                  `json:"kind"`
	Version          string                  `json:"version"`
	MinCollieVersion string                  `json:"min_collie_version,omitempty"`
	Icon             string                  `json:"icon"`
	Author           string                  `json:"author,omitempty"`
	License          string                  `json:"license,omitempty"`
	Repository       string                  `json:"repository,omitempty"`
	WebURL           string                  `json:"web_url,omitempty"`
	Requires         *LocalPluginRequires    `json:"requires,omitempty"`
	Permissions      *LocalPluginPermissions `json:"permissions,omitempty"`
	Compat           *LocalPluginCompatCheck `json:"compat,omitempty"`
	Diff             *LocalPluginUpdateDiff  `json:"diff,omitempty"`
	TargetDir        string                  `json:"target_dir"`
	AlreadyInstalled bool                    `json:"already_installed"`
	ExistingVersion  string                  `json:"existing_version,omitempty"`
	ManifestSHA256   string                  `json:"manifest_sha256"`
	Commands         map[string][]string     `json:"commands"`
	ConfigSchema     []LocalPluginField      `json:"config_schema,omitempty"`
}

type LocalPluginPreviewResponse struct {
	PreviewToken string                       `json:"preview_token"`
	SourceType   string                       `json:"source_type"`
	ResolvedRef  string                       `json:"resolved_ref,omitempty"`
	Commit       string                       `json:"commit,omitempty"`
	Plugins      []LocalPluginPreviewManifest `json:"plugins"`
}

type LocalPluginInstallRequest struct {
	PreviewToken string   `json:"preview_token"`
	SelectedIDs  []string `json:"selected_ids"`
}

type LocalPluginUpdateRequest struct {
	DryRun       bool   `json:"dry_run"`
	PreviewToken string `json:"preview_token"`
	Source       string `json:"source,omitempty"`
	Ref          string `json:"ref,omitempty"`
	NoRestart    bool   `json:"no_restart,omitempty"`
}

type LocalPluginUpdateResponse struct {
	HasUpdate       bool                        `json:"has_update"`
	PreviousVersion string                      `json:"previous_version,omitempty"`
	CurrentVersion  string                      `json:"current_version"`
	LatestVersion   string                      `json:"latest_version"`
	PreviousCommit  string                      `json:"previous_commit,omitempty"`
	CurrentCommit   string                      `json:"current_commit,omitempty"`
	LatestCommit    string                      `json:"latest_commit,omitempty"`
	Source          string                      `json:"source,omitempty"`
	SourceType      string                      `json:"source_type,omitempty"`
	Ref             string                      `json:"ref,omitempty"`
	Restarted       bool                        `json:"restarted,omitempty"`
	PreviewToken    string                      `json:"preview_token,omitempty"`
	Manifest        *LocalPluginPreviewManifest `json:"manifest,omitempty"`
	Diff            *LocalPluginUpdateDiff      `json:"diff,omitempty"`
	Plugin          *LocalPluginView            `json:"plugin,omitempty"`
	Output          string                      `json:"output,omitempty"`
}

type LocalPluginBatchUpdateRequest struct {
	DryRun       bool     `json:"dry_run,omitempty"`
	PreviewToken string   `json:"preview_token,omitempty"`
	SelectedIDs  []string `json:"selected_ids,omitempty"`
	NoRestart    bool     `json:"no_restart,omitempty"`
}

type LocalPluginBatchUpdateItem struct {
	ID             string                      `json:"id"`
	Name           string                      `json:"name,omitempty"`
	Kind           string                      `json:"kind,omitempty"`
	Status         string                      `json:"status"` // "update_available" | "updated" | "up_to_date" | "skipped" | "failed"
	HasUpdate      bool                        `json:"has_update,omitempty"`
	CurrentVersion string                      `json:"current_version,omitempty"`
	LatestVersion  string                      `json:"latest_version,omitempty"`
	CurrentCommit  string                      `json:"current_commit,omitempty"`
	LatestCommit   string                      `json:"latest_commit,omitempty"`
	Source         string                      `json:"source,omitempty"`
	SourceType     string                      `json:"source_type,omitempty"`
	Ref            string                      `json:"ref,omitempty"`
	Subpath        string                      `json:"subpath,omitempty"`
	SkipReason     string                      `json:"skip_reason,omitempty"`
	Error          string                      `json:"error,omitempty"`
	Restarted      bool                        `json:"restarted,omitempty"`
	Manifest       *LocalPluginPreviewManifest `json:"manifest,omitempty"`
	Diff           *LocalPluginUpdateDiff      `json:"diff,omitempty"`
	Plugin         *LocalPluginView            `json:"plugin,omitempty"`
	Output         string                      `json:"output,omitempty"`
}

type LocalPluginBatchUpdateSummary struct {
	Total           int `json:"total"`
	UpdateAvailable int `json:"update_available"`
	Updated         int `json:"updated"`
	UpToDate        int `json:"up_to_date"`
	Skipped         int `json:"skipped"`
	Failed          int `json:"failed"`
}

type LocalPluginBatchUpdateResponse struct {
	DryRun               bool                          `json:"dry_run"`
	PreviewToken         string                        `json:"preview_token,omitempty"`
	RequiresConfirmation bool                          `json:"requires_confirmation,omitempty"`
	Items                []LocalPluginBatchUpdateItem  `json:"items"`
	Errors               []LocalPluginLoadError        `json:"errors,omitempty"`
	Summary              LocalPluginBatchUpdateSummary `json:"summary"`
}

// ---------------------------------------------------------------- Internal record types

type discoveredLocalPlugin struct {
	id               string
	dir              string // ~/.collie/plugins/<id>
	resolvedDir      string // symlink-resolved dir
	manifestPath     string
	manifest         LocalPluginManifest
	meta             LocalPluginMeta
	isSymlink        bool
	readOnly         bool
	legacySource     string
	legacyProvider   *CLIProvider
	legacyAgent      *AgentPluginSpec
	duplicateWarning string
	permError        string
}

type cachedPluginProbe struct {
	at                  time.Time
	state               string
	rawState            string
	enabled             bool
	summary             string
	errMsg              string
	pid                 int
	uptimeSec           int64
	version             string
	webURL              string
	timedOut            bool
	hasExplicitErrJSON  bool
	consecutiveTimeouts int
	agentKind           string
	quotaKind           string
	quotaAgentKinds     []string
	quota               *PluginQuotaPayload
	contextWindow       int
	autoCompactWindow   int
}

type pluginProbeFlight struct {
	done     chan struct{}
	forced   bool
	swr      bool
	selfHeal bool
	res      cachedPluginProbe
}

type pluginSelfHeal struct {
	cancel context.CancelFunc
}

type stagedPreviewItem struct {
	id             string
	srcDir         string
	subpath        string
	manifestPath   string
	manifestSHA256 string
	manifest       LocalPluginManifest
}

type pendingPluginPreview struct {
	token      string
	source     string
	sourceType string
	repoURL    string
	ref        string
	commit     string
	tempDir    string // non-empty if Hub created a temp clone dir to clean up
	createdAt  time.Time
	forPlugin  string // non-empty if bound to a specific plugin update
	items      map[string]*stagedPreviewItem
}

type stagedSourceResult struct {
	source      string
	sourceType  string
	repoURL     string
	resolvedDir string
	tempDir     string
	resolvedRef string
	commit      string
}

type pendingBatchUpdatePreview struct {
	token         string
	createdAt     time.Time
	sources       map[string]*stagedSourceResult
	items         []LocalPluginBatchUpdateItem
	loadErrors    []LocalPluginLoadError
	sourceKeyByID map[string]string
	stagedByID    map[string]*stagedPreviewItem
}

func (b *pendingBatchUpdatePreview) cleanupTempDirs() {
	if b == nil {
		return
	}
	for _, src := range b.sources {
		if src != nil && src.tempDir != "" {
			_ = os.RemoveAll(src.tempDir)
			src.tempDir = ""
		}
	}
}

// ---------------------------------------------------------------- Manager

type LocalPluginManager struct {
	collieDir    string
	home         string
	secrets      *SecretStore
	integrations *IntegrationManager
	onChange     func()

	mu                  sync.Mutex
	pluginLocks         map[string]*sync.Mutex
	probeCache          map[string]cachedPluginProbe
	probeFlights        map[string]*pluginProbeFlight
	probeGen            map[string]uint64
	globalProbeGen      uint64
	probeTTL            time.Duration
	probeRetryBackoff   time.Duration
	probeSem            chan struct{}
	swrProbeSem         chan struct{}
	selfHeals           map[string]*pluginSelfHeal
	selfHealSchedule    []time.Duration
	selfHealJitter      float64
	selfHealMaxAttempts int
	bgCtx               context.Context
	bgCancel            context.CancelFunc
	bgWG                sync.WaitGroup
	previews            map[string]*pendingPluginPreview
	batchPreviews       map[string]*pendingBatchUpdatePreview
	lastSummary         LocalPluginsSummary
	hasSummary          bool

	// Optional per-manager overrides for deterministic unit tests.
	runGitFn   func(ctx context.Context, cwd string, args ...string) (string, error)
	runProbeFn func(ctx context.Context, it *discoveredLocalPlugin) cachedPluginProbe
}

func inferHomeForCollieDir(collieDir string) string {
	if clean := filepath.Clean(strings.TrimSpace(collieDir)); clean != "" && filepath.Base(clean) == ".collie" {
		if dir := filepath.Dir(clean); dir != "" && dir != "." {
			return dir
		}
	}
	home, _ := os.UserHomeDir()
	return home
}

func newLocalPluginManager(collieDir, home string, secrets *SecretStore, integrations *IntegrationManager, onChange func()) *LocalPluginManager {
	if home == "" {
		home = inferHomeForCollieDir(collieDir)
	}
	return &LocalPluginManager{
		collieDir:      collieDir,
		home:           home,
		secrets:        secrets,
		integrations:   integrations,
		onChange:       onChange,
		pluginLocks:    map[string]*sync.Mutex{},
		probeCache:     map[string]cachedPluginProbe{},
		probeFlights:   map[string]*pluginProbeFlight{},
		probeGen:       map[string]uint64{},
		probeSem:       make(chan struct{}, localPluginProbeConcurrency),
		swrProbeSem:    make(chan struct{}, localPluginSWRProbeConcurrency),
		selfHeals:      map[string]*pluginSelfHeal{},
		selfHealJitter: 0.25,
		previews:       map[string]*pendingPluginPreview{},
		batchPreviews:  map[string]*pendingBatchUpdatePreview{},
	}
}

func (m *LocalPluginManager) ensureProbeStateLocked() {
	if m.probeCache == nil {
		m.probeCache = map[string]cachedPluginProbe{}
	}
	if m.probeFlights == nil {
		m.probeFlights = map[string]*pluginProbeFlight{}
	}
	if m.probeGen == nil {
		m.probeGen = map[string]uint64{}
	}
	if m.probeSem == nil {
		m.probeSem = make(chan struct{}, localPluginProbeConcurrency)
	}
	if m.swrProbeSem == nil {
		m.swrProbeSem = make(chan struct{}, localPluginSWRProbeConcurrency)
	}
	if m.selfHeals == nil {
		m.selfHeals = map[string]*pluginSelfHeal{}
	}
}

func (m *LocalPluginManager) effectiveProbeTTL() time.Duration {
	m.mu.Lock()
	ttl := m.probeTTL
	m.mu.Unlock()
	if ttl > 0 {
		return ttl
	}
	return localPluginProbeCacheTTL
}

func (m *LocalPluginManager) effectiveForceRetryBackoff() time.Duration {
	m.mu.Lock()
	d := m.probeRetryBackoff
	m.mu.Unlock()
	if d > 0 {
		return d
	}
	if d < 0 {
		return 0
	}
	return localPluginForceRetryBackoff
}

func (m *LocalPluginManager) backgroundCtxLocked() context.Context {
	if m.bgCtx != nil {
		return m.bgCtx
	}
	return context.Background()
}

func (m *LocalPluginManager) currentProbeGenLocked(id string) uint64 {
	return m.globalProbeGen + m.probeGen[id]
}

// StartWarmup binds the Hub lifecycle context for async SWR refreshes and triggers
// a single non-blocking List(bgCtx, false) warmup so the first Automation open hits hot cache.
func (m *LocalPluginManager) StartWarmup(ctx context.Context) {
	if m == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	bgCtx, cancel := context.WithCancel(ctx)
	m.mu.Lock()
	m.cancelAllSelfHealsLocked()
	if m.bgCancel != nil {
		m.bgCancel()
	}
	m.bgCtx = bgCtx
	m.bgCancel = cancel
	m.mu.Unlock()
	if bgCtx.Err() != nil {
		return
	}
	m.bgWG.Add(1)
	go func() {
		defer m.bgWG.Done()
		warmCtx, warmCancel := context.WithTimeout(bgCtx, localPluginStatusMaxTimeout+10*time.Second)
		defer warmCancel()
		m.List(warmCtx, false)
	}()
}

// Stop cancels in-flight background warmup/SWR/self-heal probes and waits up to timeout.
func (m *LocalPluginManager) Stop(timeout time.Duration) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.cancelAllSelfHealsLocked()
	cancel := m.bgCancel
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if timeout <= 0 {
		m.bgWG.Wait()
		return
	}
	done := make(chan struct{})
	go func() {
		m.bgWG.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(timeout):
	}
}

func (m *LocalPluginManager) lockFor(id string) *sync.Mutex {
	m.mu.Lock()
	defer m.mu.Unlock()
	lk := m.pluginLocks[id]
	if lk == nil {
		lk = &sync.Mutex{}
		m.pluginLocks[id] = lk
	}
	return lk
}

func (m *LocalPluginManager) pluginsRoot() string {
	return filepath.Join(m.collieDir, "plugins")
}

func (m *LocalPluginManager) configBackupsRoot() string {
	return filepath.Join(m.pluginsRoot(), ".config-backups")
}

func (m *LocalPluginManager) secretNamespace(id string) string {
	return "plugin:" + id
}

func displayPathInHome(home, p string) string {
	if p == "" {
		return ""
	}
	clean := filepath.Clean(p)
	if home != "" {
		h := filepath.Clean(home)
		if clean == h {
			return "~"
		}
		if strings.HasPrefix(clean, h+string(os.PathSeparator)) {
			return "~" + clean[len(h):]
		}
		if hEval, err := filepath.EvalSymlinks(h); err == nil {
			hEval = filepath.Clean(hEval)
			if hEval != h {
				if clean == hEval {
					return "~"
				}
				if strings.HasPrefix(clean, hEval+string(os.PathSeparator)) {
					return "~" + clean[len(hEval):]
				}
			}
		}
	}
	return clean
}

func (m *LocalPluginManager) displayPath(p string) string {
	return displayPathInHome(m.home, p)
}

func (m *LocalPluginManager) notifyChanged() {
	if m.onChange != nil {
		m.onChange()
	}
}

func (m *LocalPluginManager) invalidateCache(id string) {
	m.mu.Lock()
	m.ensureProbeStateLocked()
	if id == "" {
		m.probeCache = map[string]cachedPluginProbe{}
		m.probeFlights = map[string]*pluginProbeFlight{}
		m.globalProbeGen++
		m.cancelAllSelfHealsLocked()
	} else {
		delete(m.probeCache, id)
		delete(m.probeFlights, id)
		m.probeGen[id]++
		m.cancelSelfHealLocked(id)
	}
	m.mu.Unlock()
}

// Summary returns the cached local plugin counts without blocking on subprocesses.
// Used by GET /api/super & SSE ticks so the sidebar badge reacts without polling.
func (m *LocalPluginManager) Summary() LocalPluginsSummary {
	if m == nil {
		return LocalPluginsSummary{}
	}
	m.mu.Lock()
	if m.hasSummary {
		s := m.lastSummary
		m.mu.Unlock()
		return s
	}
	m.mu.Unlock()

	// Fast filesystem-only count before first full List().
	items, errs := m.discover()
	var s LocalPluginsSummary
	s.Total = len(items)
	for _, it := range items {
		if it.permError != "" {
			s.Error++
		}
	}
	s.Error += len(errs)
	return s
}

// ---------------------------------------------------------------- Redaction & validation

// redactPluginText scrubs both registered secrets from SecretStore and generic
// bearer tokens / key=value secrets / PEM private keys before text leaves Hub.
func redactPluginText(secrets *SecretStore, text string) string {
	if text == "" {
		return ""
	}
	out := text
	if secrets != nil {
		out = secrets.Redact(out)
	}
	out = redactPEMRe.ReplaceAllString(out, "[REDACTED_PRIVATE_KEY]")
	out = redactBearerRe.ReplaceAllString(out, "${1}[REDACTED]")
	out = redactKVSecRe.ReplaceAllString(out, "${1}[REDACTED]${3}")
	out = redactPrefixRe.ReplaceAllString(out, "[REDACTED]")
	return out
}

func validateLocalPluginID(id string) error {
	if id == "" {
		return &localPluginBadRequestError{"plugin id is required"}
	}
	if !localPluginIDRe.MatchString(id) {
		return &localPluginBadRequestError{fmt.Sprintf("invalid plugin id %q (must match ^[a-z0-9][a-z0-9_-]{0,31}$)", id)}
	}
	if localPluginReserved[id] {
		return &localPluginBadRequestError{fmt.Sprintf("plugin id %q is reserved", id)}
	}
	return nil
}

func defaultIconForKind(kind string) string {
	switch kind {
	case "provider":
		return "git"
	case "bridge":
		return "cpu"
	default:
		return "plug"
	}
}

func validateCmdArgv(field string, argv []string) error {
	if len(argv) == 0 {
		return nil
	}
	if len(argv) > localPluginMaxCmdArgs {
		return fmt.Errorf("%s has too many arguments (max %d)", field, localPluginMaxCmdArgs)
	}
	if strings.TrimSpace(argv[0]) == "" {
		return fmt.Errorf("%s[0] executable cannot be empty", field)
	}
	for i, arg := range argv {
		if len(arg) > localPluginMaxCmdArgLen {
			return fmt.Errorf("%s[%d] exceeds max length %d", field, i, localPluginMaxCmdArgLen)
		}
		if strings.ContainsAny(arg, "\x00\r\n") {
			return fmt.Errorf("%s[%d] contains forbidden control character", field, i)
		}
	}
	// Reject shell metacharacters or unknown variable expansions in argv[0].
	exe := strings.TrimSpace(argv[0])
	stripped := exe
	for _, ph := range []string{"${PLUGIN_DIR}", "${CONFIG_FILE}", "${COLLIE_DIR}", "${UID}"} {
		stripped = strings.ReplaceAll(stripped, ph, "")
	}
	if strings.ContainsAny(stripped, " \t;&|`$<>()*?[]{}!\"'\\") {
		return fmt.Errorf("%s[0] %q contains forbidden shell characters (use argv array, no shell string)", field, exe)
	}
	return nil
}

func hasPathTraversalSegment(raw string) bool {
	if raw == "" {
		return false
	}
	if strings.ContainsAny(raw, "\x00\r\n") {
		return true
	}
	parts := strings.FieldsFunc(raw, func(r rune) bool { return r == '/' || r == '\\' })
	for _, p := range parts {
		if p == ".." {
			return true
		}
	}
	return false
}

func validatePluginBinName(field, raw string) (string, error) {
	b := strings.TrimSpace(raw)
	if b == "" {
		return "", fmt.Errorf("%s: binary name cannot be empty", field)
	}
	if len(b) > 256 {
		return "", fmt.Errorf("%s: binary name %q is too long", field, b)
	}
	if strings.ContainsAny(b, "\x00\r\n") {
		return "", fmt.Errorf("%s: binary name %q contains forbidden control character", field, b)
	}
	if hasPathTraversalSegment(b) {
		return "", fmt.Errorf("%s: binary name %q must not contain path traversal", field, b)
	}
	if strings.ContainsAny(b, " \t;&|`$<>()*?[]{}!\"'\\") {
		return "", fmt.Errorf("%s: binary name %q contains forbidden shell characters", field, b)
	}
	return b, nil
}

// validatePluginWebURL enforces a strict http:// or https:// scheme allowlist
// with a non-empty host and no embedded credentials or control characters.
func validatePluginWebURL(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", nil
	}
	if len(s) > localPluginMaxWebURLLen {
		return "", fmt.Errorf("web_url is too long (max %d bytes)", localPluginMaxWebURLLen)
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f || r == ' ' || r == '\t' {
			return "", fmt.Errorf("invalid web_url %q (contains forbidden whitespace or control character)", s)
		}
	}
	u, err := url.Parse(s)
	if err != nil {
		return "", fmt.Errorf("invalid web_url %q: %w", s, err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", fmt.Errorf("invalid web_url %q (only http:// and https:// URLs are allowed)", s)
	}
	if u.Opaque != "" || u.Host == "" || u.Hostname() == "" {
		return "", fmt.Errorf("invalid web_url %q (must include a valid host)", s)
	}
	if u.User != nil {
		return "", fmt.Errorf("invalid web_url %q (embedded credentials are not allowed)", s)
	}
	if strings.Contains(u.Hostname(), ":") && !strings.HasPrefix(u.Host, "[") {
		return "", fmt.Errorf("invalid web_url %q (invalid IPv6 host)", s)
	}
	return scheme + s[len(u.Scheme):], nil
}

func validateLocalPluginManifest(mf *LocalPluginManifest, expectedID string) error {
	if mf.SchemaVersion < 0 || mf.SchemaVersion > localPluginMaxSchemaVersion {
		return fmt.Errorf("unsupported schema_version %d (supported: 1, %d)", mf.SchemaVersion, localPluginMaxSchemaVersion)
	}
	mf.ID = strings.ToLower(strings.TrimSpace(mf.ID))
	if err := validateLocalPluginID(mf.ID); err != nil {
		return err
	}
	if expectedID != "" && mf.ID != expectedID {
		return fmt.Errorf("manifest id %q does not match directory name %q", mf.ID, expectedID)
	}
	mf.Name = strings.TrimSpace(mf.Name)
	if mf.Name == "" {
		return errors.New("name is required")
	}
	if utf8.RuneCountInString(mf.Name) > 64 {
		return errors.New("name is too long (max 64 characters)")
	}
	mf.Subtitle = strings.TrimSpace(mf.Subtitle)
	mf.Description = strings.TrimSpace(mf.Description)
	if mf.Description == "" {
		return errors.New("description is required")
	}
	if utf8.RuneCountInString(mf.Description) > 400 {
		return errors.New("description is too long (max 400 characters)")
	}
	mf.Kind = strings.ToLower(strings.TrimSpace(mf.Kind))
	if !localPluginKinds[mf.Kind] {
		return fmt.Errorf("invalid kind %q (must be service, provider, or bridge)", mf.Kind)
	}
	mf.Version = strings.TrimSpace(mf.Version)
	if mf.Version == "" || !localPluginSemverRe.MatchString(mf.Version) {
		return fmt.Errorf("invalid version %q (expected SemVer like 1.0.0)", mf.Version)
	}
	mf.MinCollieVersion = strings.TrimSpace(mf.MinCollieVersion)
	if mf.MinCollieVersion != "" && !localPluginSemverRe.MatchString(mf.MinCollieVersion) {
		return fmt.Errorf("invalid min_collie_version %q (expected SemVer like 0.3.5)", mf.MinCollieVersion)
	}
	mf.Author = strings.TrimSpace(mf.Author)
	if strings.ContainsAny(mf.Author, "\x00\r\n") || utf8.RuneCountInString(mf.Author) > 128 {
		return errors.New("invalid author (must be single-line and <= 128 characters)")
	}
	mf.License = strings.TrimSpace(mf.License)
	if strings.ContainsAny(mf.License, "\x00\r\n") || utf8.RuneCountInString(mf.License) > 64 {
		return errors.New("invalid license (must be single-line and <= 64 characters)")
	}
	mf.Repository = strings.TrimSpace(mf.Repository)
	if mf.Repository != "" {
		if len(mf.Repository) > 512 || strings.ContainsAny(mf.Repository, " \t\x00\r\n") {
			return fmt.Errorf("invalid repository %q", mf.Repository)
		}
		lowRepo := strings.ToLower(mf.Repository)
		switch {
		case strings.HasPrefix(lowRepo, "https://"), strings.HasPrefix(lowRepo, "ssh://"):
			if u, err := url.Parse(mf.Repository); err != nil || u.Host == "" {
				return fmt.Errorf("invalid repository URL %q", mf.Repository)
			}
		case localPluginGitAtRe.MatchString(mf.Repository):
			// valid git@host:path
		default:
			return fmt.Errorf("invalid repository %q (only https://, ssh://, or git@ URLs are allowed)", mf.Repository)
		}
	}
	cleanWebURL, err := validatePluginWebURL(mf.WebURL)
	if err != nil {
		return err
	}
	mf.WebURL = cleanWebURL
	if len(mf.Keywords) > 0 {
		if len(mf.Keywords) > 20 {
			return errors.New("keywords has too many entries (max 20)")
		}
		cleanKW := make([]string, 0, len(mf.Keywords))
		for _, rawKW := range mf.Keywords {
			kw := strings.TrimSpace(rawKW)
			if kw == "" || strings.ContainsAny(kw, "\x00\r\n") || utf8.RuneCountInString(kw) > 32 {
				return fmt.Errorf("invalid keyword %q", rawKW)
			}
			if !slices.Contains(cleanKW, kw) {
				cleanKW = append(cleanKW, kw)
			}
		}
		mf.Keywords = cleanKW
	}
	if mf.Requires != nil {
		if len(mf.Requires.OS) > 0 {
			cleanOS := make([]string, 0, len(mf.Requires.OS))
			for _, rawOS := range mf.Requires.OS {
				o := strings.ToLower(strings.TrimSpace(rawOS))
				if !localPluginSupportedOS[o] {
					return fmt.Errorf("requires.os: unsupported os %q (must be linux, darwin, or windows)", rawOS)
				}
				if !slices.Contains(cleanOS, o) {
					cleanOS = append(cleanOS, o)
				}
			}
			mf.Requires.OS = cleanOS
		}
		if len(mf.Requires.Bins) > 0 {
			cleanBins := make([]string, 0, len(mf.Requires.Bins))
			for _, rawBin := range mf.Requires.Bins {
				b, err := validatePluginBinName("requires.bins", rawBin)
				if err != nil {
					return err
				}
				if !slices.Contains(cleanBins, b) {
					cleanBins = append(cleanBins, b)
				}
			}
			mf.Requires.Bins = cleanBins
		}
		if len(mf.Requires.MinVersions) > 0 {
			cleanMV := make(map[string]string, len(mf.Requires.MinVersions))
			for rawBin, rawVer := range mf.Requires.MinVersions {
				b, err := validatePluginBinName("requires.min_versions", rawBin)
				if err != nil {
					return err
				}
				v := strings.TrimSpace(rawVer)
				if v == "" || !localPluginMinVerRe.MatchString(v) {
					return fmt.Errorf("requires.min_versions[%s]: invalid version %q", b, rawVer)
				}
				cleanMV[b] = v
			}
			mf.Requires.MinVersions = cleanMV
		}
	}
	if mf.Permissions != nil {
		mf.Permissions.Access = strings.ToLower(strings.TrimSpace(mf.Permissions.Access))
		if mf.Permissions.Access != "" && !localPluginAccessLevels[mf.Permissions.Access] {
			return fmt.Errorf("permissions.access: invalid value %q (must be read_only or read_write)", mf.Permissions.Access)
		}
		if len(mf.Permissions.HubScopes) > 0 {
			cleanScopes := make([]string, 0, len(mf.Permissions.HubScopes))
			for _, rawScope := range mf.Permissions.HubScopes {
				sc := strings.ToLower(strings.TrimSpace(rawScope))
				if sc == "" || !localPluginScopeRe.MatchString(sc) {
					return fmt.Errorf("permissions.hub_scopes: invalid scope %q", rawScope)
				}
				if !slices.Contains(cleanScopes, sc) {
					cleanScopes = append(cleanScopes, sc)
				}
			}
			mf.Permissions.HubScopes = cleanScopes
		}
		if len(mf.Permissions.Network) > 0 {
			cleanNet := make([]string, 0, len(mf.Permissions.Network))
			for _, rawHost := range mf.Permissions.Network {
				h := strings.TrimSpace(rawHost)
				if h == "" || len(h) > 253 || strings.ContainsAny(h, " \t\x00\r\n") {
					return fmt.Errorf("permissions.network: invalid host %q", rawHost)
				}
				if !slices.Contains(cleanNet, h) {
					cleanNet = append(cleanNet, h)
				}
			}
			mf.Permissions.Network = cleanNet
		}
		mf.Permissions.WriteConfirmation = strings.ToLower(strings.TrimSpace(mf.Permissions.WriteConfirmation))
		if mf.Permissions.WriteConfirmation != "" && !localPluginWriteConfirmations[mf.Permissions.WriteConfirmation] {
			return fmt.Errorf("permissions.write_confirmation: invalid value %q (must be owner_only, required, always, or none)", mf.Permissions.WriteConfirmation)
		}
	}
	mf.Icon = strings.ToLower(strings.TrimSpace(mf.Icon))
	if mf.Icon == "" {
		mf.Icon = defaultIconForKind(mf.Kind)
	} else if !localPluginIcons[mf.Icon] {
		mf.Icon = defaultIconForKind(mf.Kind)
	}

	if mf.StatusTimeoutSec < 0 {
		mf.StatusTimeoutSec = 0
	} else if mf.StatusTimeoutSec > localPluginMaxStatusTimeoutSec {
		mf.StatusTimeoutSec = localPluginMaxStatusTimeoutSec
	}
	mf.QuotaKind = normalizeOptionalQuotaKind(mf.QuotaKind)
	if err := validateOptionalQuotaKind(mf.QuotaKind); err != nil {
		return err
	}
	if err := validateOptionalContextWindows(mf.ContextWindow, mf.AutoCompactWindow); err != nil {
		return err
	}

	for _, pair := range []struct {
		name string
		argv []string
	}{
		{"status_cmd", mf.StatusCmd},
		{"start_cmd", mf.StartCmd},
		{"stop_cmd", mf.StopCmd},
		{"restart_cmd", mf.RestartCmd},
		{"doctor_cmd", mf.DoctorCmd},
		{"install_cmd", mf.InstallCmd},
		{"update_cmd", mf.UpdateCmd},
		{"uninstall_cmd", mf.UninstallCmd},
	} {
		if err := validateCmdArgv(pair.name, pair.argv); err != nil {
			return err
		}
	}
	if mf.Logs != nil {
		if err := validateLogsSpec("logs", mf.Logs); err != nil {
			return err
		}
	}
	for plat, ov := range mf.Platforms {
		if ov == nil {
			continue
		}
		if plat != "linux" && plat != "darwin" && plat != "windows" {
			return fmt.Errorf("unsupported platform override %q", plat)
		}
		for _, pair := range []struct {
			name string
			argv []string
		}{
			{"platforms." + plat + ".status_cmd", ov.StatusCmd},
			{"platforms." + plat + ".start_cmd", ov.StartCmd},
			{"platforms." + plat + ".stop_cmd", ov.StopCmd},
			{"platforms." + plat + ".restart_cmd", ov.RestartCmd},
		} {
			if err := validateCmdArgv(pair.name, pair.argv); err != nil {
				return err
			}
		}
		if ov.Logs != nil {
			if err := validateLogsSpec("platforms."+plat+".logs", ov.Logs); err != nil {
				return err
			}
		}
	}

	if hasPathTraversalSegment(mf.ConfigFile) {
		return fmt.Errorf("config_file %q must not contain path traversal", mf.ConfigFile)
	}
	if hasPathTraversalSegment(mf.ProviderFile) {
		return fmt.Errorf("provider_file %q must not contain path traversal", mf.ProviderFile)
	}
	if hasPathTraversalSegment(mf.AgentFile) {
		return fmt.Errorf("agent_file %q must not contain path traversal", mf.AgentFile)
	}

	seenKeys := map[string]bool{}
	for i := range mf.ConfigSchema {
		f := &mf.ConfigSchema[i]
		f.Key = strings.TrimSpace(f.Key)
		if !localPluginFieldKey.MatchString(f.Key) {
			return fmt.Errorf("config_schema[%d]: invalid key %q", i, f.Key)
		}
		if seenKeys[f.Key] {
			return fmt.Errorf("config_schema: duplicate key %q", f.Key)
		}
		seenKeys[f.Key] = true
		f.Label = strings.TrimSpace(f.Label)
		if f.Label == "" {
			f.Label = f.Key
		}
		f.Type = strings.ToLower(strings.TrimSpace(f.Type))
		if !localPluginFieldTypes[f.Type] {
			return fmt.Errorf("config_schema[%s]: unsupported type %q", f.Key, f.Type)
		}
		f.Target = strings.ToLower(strings.TrimSpace(f.Target))
		if f.Type == "secret" {
			// Secrets ALWAYS live in secrets.json and never in config.json/agent.json.
			f.Target = ""
			f.Env = strings.TrimSpace(f.Env)
			if f.Env != "" && !pluginEnvKeyRe.MatchString(f.Env) {
				return fmt.Errorf("config_schema[%s]: invalid env %q", f.Key, f.Env)
			}
		} else {
			if f.Target == "" {
				f.Target = "config"
			}
			if f.Target != "config" && f.Target != "agent_env" {
				return fmt.Errorf("config_schema[%s]: invalid target %q", f.Key, f.Target)
			}
			if f.Target == "agent_env" && !pluginEnvKeyRe.MatchString(f.Key) {
				return fmt.Errorf("config_schema[%s]: agent_env key must be a valid env identifier", f.Key)
			}
		}
		if f.Type == "select" && len(f.Options) == 0 {
			return fmt.Errorf("config_schema[%s]: select field requires options", f.Key)
		}
		if f.Type == "number" && f.Min != nil && f.Max != nil && *f.Min > *f.Max {
			return fmt.Errorf("config_schema[%s]: min cannot exceed max", f.Key)
		}
	}
	return nil
}

func validateLogsSpec(field string, l *LocalPluginLogsSpec) error {
	l.Type = strings.ToLower(strings.TrimSpace(l.Type))
	switch l.Type {
	case "file":
		l.Path = strings.TrimSpace(l.Path)
		if l.Path == "" {
			return fmt.Errorf("%s.path is required when type is file", field)
		}
		if hasPathTraversalSegment(l.Path) {
			return fmt.Errorf("%s.path %q must not contain path traversal", field, l.Path)
		}
	case "cmd":
		if len(l.Cmd) == 0 {
			return fmt.Errorf("%s.cmd is required when type is cmd", field)
		}
		if err := validateCmdArgv(field+".cmd", l.Cmd); err != nil {
			return err
		}
	default:
		return fmt.Errorf("%s.type %q must be file or cmd", field, l.Type)
	}
	if l.TailLines < 0 || l.TailLines > localPluginMaxLogLines {
		l.TailLines = clampLogLines(l.TailLines)
	}
	return nil
}

func clampLogLines(n int) int {
	if n <= 0 {
		return localPluginDefaultLogLines
	}
	if n > localPluginMaxLogLines {
		return localPluginMaxLogLines
	}
	return n
}

func checkSafeFilePerms(path string) error {
	fi, err := os.Stat(path)
	if err != nil {
		return err
	}
	if fi.Mode().Perm()&0o022 != 0 {
		return fmt.Errorf("insecure file permissions (%#o) on %s; run chmod go-w to allow execution", fi.Mode().Perm(), path)
	}
	return nil
}

// evalSymlinksLoose resolves symlinks for p even when one or more trailing
// path segments do not exist yet. It walks upward with os.Lstat to find the
// nearest existing ancestor, resolves symlinks on that ancestor, and rejoins
// the missing tail segments. If symlink resolution fails (for example, on a
// broken symlink), it falls back to filepath.Clean(p) so containment checks
// remain fail-closed.
func evalSymlinksLoose(p string) string {
	if p == "" {
		return ""
	}
	clean := filepath.Clean(p)
	cur := clean
	var missingRev []string
	for {
		if _, err := os.Lstat(cur); err == nil {
			break
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return clean
		}
		missingRev = append(missingRev, filepath.Base(cur))
		cur = parent
	}
	realAnc, err := filepath.EvalSymlinks(cur)
	if err != nil {
		return clean
	}
	if len(missingRev) == 0 {
		return filepath.Clean(realAnc)
	}
	parts := make([]string, 0, 1+len(missingRev))
	parts = append(parts, realAnc)
	for i := len(missingRev) - 1; i >= 0; i-- {
		parts = append(parts, missingRev[i])
	}
	return filepath.Join(parts...)
}

func isWithinDir(target, root string) bool {
	if root == "" || target == "" {
		return false
	}
	rClean := evalSymlinksLoose(root)
	tClean := evalSymlinksLoose(target)
	rel, err := filepath.Rel(rClean, tClean)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)))
}

// ---------------------------------------------------------------- Effective manifest helpers

func effectiveStatusTimeout(mf *LocalPluginManifest) time.Duration {
	if mf == nil || mf.StatusTimeoutSec <= 0 {
		return localPluginStatusTimeout
	}
	sec := mf.StatusTimeoutSec
	if sec > localPluginMaxStatusTimeoutSec {
		sec = localPluginMaxStatusTimeoutSec
	}
	return time.Duration(sec) * time.Second
}

func (m *LocalPluginManager) effectiveCommands(mf *LocalPluginManifest) (status, start, stop, restart []string, logs *LocalPluginLogsSpec) {
	status = mf.StatusCmd
	start = mf.StartCmd
	stop = mf.StopCmd
	restart = mf.RestartCmd
	logs = mf.Logs
	if ov := mf.Platforms[runtime.GOOS]; ov != nil {
		if len(ov.StatusCmd) > 0 {
			status = ov.StatusCmd
		}
		if len(ov.StartCmd) > 0 {
			start = ov.StartCmd
		}
		if len(ov.StopCmd) > 0 {
			stop = ov.StopCmd
		}
		if len(ov.RestartCmd) > 0 {
			restart = ov.RestartCmd
		}
		if ov.Logs != nil {
			logs = ov.Logs
		}
	}
	return
}

func (m *LocalPluginManager) resolvePlaceholderPath(raw, pluginDir, configPath string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	s = strings.ReplaceAll(s, "${PLUGIN_DIR}", pluginDir)
	s = strings.ReplaceAll(s, "${COLLIE_DIR}", m.collieDir)
	if configPath != "" {
		s = strings.ReplaceAll(s, "${CONFIG_FILE}", configPath)
	}
	s = strings.ReplaceAll(s, "${UID}", strconv.Itoa(os.Getuid()))
	if (s == "~" || strings.HasPrefix(s, "~/")) && m.home != "" {
		s = expandIn(m.home, s)
	} else if !filepath.IsAbs(s) && pluginDir != "" && (strings.HasPrefix(s, "./") || strings.Contains(s, "/")) {
		s = filepath.Join(pluginDir, s)
	}
	return filepath.Clean(s)
}

func canonicalPluginPath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	return evalSymlinksLoose(p)
}

func sameLocalPluginFile(a, b string) bool {
	ca := canonicalPluginPath(a)
	cb := canonicalPluginPath(b)
	if ca == "" || cb == "" {
		return false
	}
	if ca == cb {
		return true
	}
	fiA, errA := os.Stat(ca)
	fiB, errB := os.Stat(cb)
	return errA == nil && errB == nil && os.SameFile(fiA, fiB)
}

func (m *LocalPluginManager) resolveConfigPath(it *discoveredLocalPlugin) (string, error) {
	defaultPath := filepath.Join(it.resolvedDir, "config.json")
	raw := strings.TrimSpace(it.manifest.ConfigFile)
	if raw == "" {
		return defaultPath, nil
	}
	if hasPathTraversalSegment(raw) {
		return "", &localPluginBadRequestError{"config_file contains path traversal"}
	}
	resolved := m.resolvePlaceholderPath(raw, it.resolvedDir, defaultPath)
	if !filepath.IsAbs(resolved) {
		resolved = filepath.Join(it.resolvedDir, resolved)
	}
	resolved = filepath.Clean(resolved)
	if !isWithinDir(resolved, it.resolvedDir) && !isWithinDir(resolved, m.collieDir) && !isWithinDir(resolved, m.home) {
		return "", &localPluginBadRequestError{"config_file must reside within plugin directory, ~/.collie, or home directory"}
	}
	return resolved, nil
}

func (m *LocalPluginManager) resolveSubSpecPath(raw, pluginDir string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	if hasPathTraversalSegment(raw) {
		return "", fmt.Errorf("path %q must not contain '..'", raw)
	}
	resolved := m.resolvePlaceholderPath(raw, pluginDir, "")
	if !filepath.IsAbs(resolved) {
		resolved = filepath.Join(pluginDir, resolved)
	}
	resolved = filepath.Clean(resolved)
	if !isWithinDir(resolved, pluginDir) && !isWithinDir(resolved, m.collieDir) {
		return "", fmt.Errorf("referenced file %q escapes plugin and ~/.collie directories", raw)
	}
	return resolved, nil
}

func (m *LocalPluginManager) resolveLogFilePath(raw string, it *discoveredLocalPlugin, configPath string) (string, error) {
	if hasPathTraversalSegment(raw) {
		return "", &localPluginBadRequestError{"log path contains path traversal"}
	}
	resolved := m.resolvePlaceholderPath(raw, it.resolvedDir, configPath)
	if !filepath.IsAbs(resolved) {
		resolved = filepath.Join(it.resolvedDir, resolved)
	}
	resolved = filepath.Clean(resolved)
	tmpDir := os.TempDir()
	if !isWithinDir(resolved, it.resolvedDir) && !isWithinDir(resolved, m.collieDir) && !isWithinDir(resolved, m.home) && !isWithinDir(resolved, tmpDir) {
		return "", &localPluginBadRequestError{"log file path must reside within plugin directory, ~/.collie, home, or temp directory"}
	}
	return resolved, nil
}

func (m *LocalPluginManager) expandArgv(argv []string, pluginDir, configPath string, extraReplace map[string]string) ([]string, error) {
	if len(argv) == 0 {
		return nil, errors.New("empty command")
	}
	out := make([]string, len(argv))
	uidStr := strconv.Itoa(os.Getuid())
	for i, a := range argv {
		s := a
		s = strings.ReplaceAll(s, "${PLUGIN_DIR}", pluginDir)
		s = strings.ReplaceAll(s, "${COLLIE_DIR}", m.collieDir)
		if configPath != "" {
			s = strings.ReplaceAll(s, "${CONFIG_FILE}", configPath)
		}
		s = strings.ReplaceAll(s, "${UID}", uidStr)
		for k, v := range extraReplace {
			s = strings.ReplaceAll(s, k, v)
		}
		if (s == "~" || strings.HasPrefix(s, "~/")) && m.home != "" {
			s = expandIn(m.home, s)
		} else if i == 0 && strings.HasPrefix(s, "./") && pluginDir != "" {
			s = filepath.Clean(filepath.Join(pluginDir, s))
		}
		if strings.ContainsAny(s, "\x00\r\n") {
			return nil, fmt.Errorf("expanded argument %d contains forbidden control character", i)
		}
		out[i] = s
	}
	// If argv[0] is a local path inside pluginDir or explicit path, verify safe permissions.
	if strings.Contains(out[0], string(os.PathSeparator)) {
		if fi, err := os.Stat(out[0]); err == nil && !fi.IsDir() {
			if fi.Mode().Perm()&0o022 != 0 {
				return nil, fmt.Errorf("insecure executable permissions (%#o) on %s; run chmod go-w", fi.Mode().Perm(), m.displayPath(out[0]))
			}
		}
	}
	return out, nil
}

func (m *LocalPluginManager) secretEnvForPlugin(id string, schema []LocalPluginField) map[string]string {
	if m.secrets == nil {
		return nil
	}
	stored := m.secrets.Get(m.secretNamespace(id))
	if len(stored) == 0 {
		return nil
	}
	envMap := map[string]string{}
	for _, f := range schema {
		if f.Type != "secret" {
			continue
		}
		val := strings.TrimSpace(stored[f.Key])
		if val == "" {
			continue
		}
		envName := strings.TrimSpace(f.Env)
		if envName == "" && pluginEnvKeyRe.MatchString(f.Key) {
			envName = f.Key
		}
		if envName != "" && pluginEnvKeyRe.MatchString(envName) {
			envMap[envName] = val
		}
	}
	return envMap
}

// isHubSensitiveEnvKey reports whether an environment key belongs to Collie Hub
// or Herdr runtime internals and must be stripped before launching plugin subprocesses.
func isHubSensitiveEnvKey(key string) bool {
	up := strings.ToUpper(strings.TrimSpace(key))
	if up == "" {
		return false
	}
	if strings.HasPrefix(up, "COLLIE_") || strings.HasPrefix(up, "HERDR_") {
		return true
	}
	return false
}

// isCollieSecretEnvKey reports whether an environment key carries Hub credentials
// or server control settings that must never leak even to ACP bridge worker processes.
func isCollieSecretEnvKey(key string) bool {
	up := strings.ToUpper(strings.TrimSpace(key))
	if !strings.HasPrefix(up, "COLLIE_") {
		return false
	}
	switch up {
	case "COLLIE_TOKEN", "COLLIE_ADDR", "COLLIE_URL", "COLLIE_UI":
		return true
	}
	for _, kw := range []string{"TOKEN", "SECRET", "KEY", "PASS", "AUTH", "CREDENTIAL", "COOKIE", "SESSION"} {
		if strings.Contains(up, kw) {
			return true
		}
	}
	return false
}

// sanitizePluginBaseEnv strips Hub and Herdr sensitive/control variables from
// the inherited process environment, retaining only base system environment.
func sanitizePluginBaseEnv(base []string) []string {
	out := make([]string, 0, len(base))
	for _, kv := range base {
		k, _, ok := strings.Cut(kv, "=")
		if ok && isHubSensitiveEnvKey(k) {
			continue
		}
		out = append(out, kv)
	}
	return out
}

// stripCollieSecretEnv strips COLLIE_TOKEN and other Collie Hub secret/control
// env vars while keeping non-secret worker context (e.g. COLLIE_HOME, HERDR_PANE_ID).
func stripCollieSecretEnv(base []string) []string {
	out := make([]string, 0, len(base))
	for _, kv := range base {
		k, _, ok := strings.Cut(kv, "=")
		if ok && isCollieSecretEnvKey(k) {
			continue
		}
		out = append(out, kv)
	}
	return out
}

func (m *LocalPluginManager) runPluginCmd(ctx context.Context, it *discoveredLocalPlugin, rawArgv []string, timeout time.Duration, extraReplace map[string]string) (stdout, stderr []byte, exitCode int, err error) {
	if it.permError != "" {
		return nil, nil, -1, errors.New(it.permError)
	}
	cfgPath, err := m.resolveConfigPath(it)
	if err != nil {
		return nil, nil, -1, err
	}
	argv, err := m.expandArgv(rawArgv, it.resolvedDir, cfgPath, extraReplace)
	if err != nil {
		return nil, nil, -1, err
	}
	exe := argv[0]
	if !strings.Contains(exe, string(os.PathSeparator)) {
		if found := findBin(exe, m.home); found != "" {
			exe = found
		}
	}
	tctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(tctx, exe, argv[1:]...)
	cmd.Dir = it.resolvedDir
	configureCLIProcGroup(cmd)
	baseEnv := sanitizePluginBaseEnv(os.Environ())
	pluginMetaEnv := map[string]string{
		"COLLIE_PLUGIN_ID":   it.id,
		"COLLIE_PLUGIN_DIR":  it.resolvedDir,
		"COLLIE_CONFIG_FILE": cfgPath,
		"COLLIE_DIR":         m.collieDir,
	}
	secEnv := m.secretEnvForPlugin(it.id, it.manifest.ConfigSchema)
	cmd.Env = mergePluginEnv(baseEnv, secEnv, pluginMetaEnv)

	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &limitedWriter{w: &outBuf, max: localPluginMaxLogBytes + 4096}
	cmd.Stderr = &limitedWriter{w: &errBuf, max: 32 * 1024}

	runErr := cmd.Run()
	if runErr == nil {
		return outBuf.Bytes(), errBuf.Bytes(), 0, nil
	}
	if errors.Is(tctx.Err(), context.DeadlineExceeded) {
		return outBuf.Bytes(), errBuf.Bytes(), -1, fmt.Errorf("command timed out after %s", timeout)
	}
	var ee *exec.ExitError
	if errors.As(runErr, &ee) {
		return outBuf.Bytes(), errBuf.Bytes(), ee.ExitCode(), runErr
	}
	return outBuf.Bytes(), errBuf.Bytes(), -1, runErr
}

type limitedWriter struct {
	w   io.Writer
	n   int
	max int
}

func (l *limitedWriter) Write(p []byte) (int, error) {
	if l.n >= l.max {
		return len(p), nil
	}
	rem := l.max - l.n
	if len(p) > rem {
		p = p[:rem]
	}
	n, err := l.w.Write(p)
	l.n += n
	return len(p), err
}

// ---------------------------------------------------------------- Discovery & legacy projection

func readLocalPluginMeta(dir string) LocalPluginMeta {
	raw, err := os.ReadFile(filepath.Join(dir, ".meta.json"))
	if err != nil {
		return LocalPluginMeta{}
	}
	var meta LocalPluginMeta
	_ = json.Unmarshal(raw, &meta)
	return meta
}

func writeLocalPluginMeta(dir string, meta LocalPluginMeta) error {
	b, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	return writeFileAtomic0600(filepath.Join(dir, ".meta.json"), b)
}

func writeFileAtomic0600(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpPath, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func loadLocalPluginManifestFile(path, expectedID string) (LocalPluginManifest, string, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return LocalPluginManifest{}, "", err
	}
	if !fi.Mode().IsRegular() {
		return LocalPluginManifest{}, "", errors.New("plugin.json is not a regular file")
	}
	if fi.Size() > localPluginMaxManifestBytes {
		return LocalPluginManifest{}, "", fmt.Errorf("plugin.json too large (%d bytes; max %d)", fi.Size(), localPluginMaxManifestBytes)
	}
	permErr := ""
	if fi.Mode().Perm()&0o022 != 0 {
		permErr = fmt.Sprintf("plugin.json has insecure permissions (%#o); run chmod go-w %s", fi.Mode().Perm(), path)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return LocalPluginManifest{}, permErr, err
	}
	var mf LocalPluginManifest
	if err := json.Unmarshal(raw, &mf); err != nil {
		return LocalPluginManifest{}, permErr, fmt.Errorf("parse plugin.json: %w", err)
	}
	if err := validateLocalPluginManifest(&mf, expectedID); err != nil {
		return LocalPluginManifest{}, permErr, err
	}
	return mf, permErr, nil
}

func (m *LocalPluginManager) managesProviderFile(it *discoveredLocalPlugin, candidatePath string) bool {
	if it == nil || it.readOnly || it.manifest.Kind != "provider" || it.manifest.Provider != nil {
		return false
	}
	if strings.TrimSpace(it.manifest.ProviderFile) == "" {
		return false
	}
	resolved, err := m.resolveSubSpecPath(it.manifest.ProviderFile, it.resolvedDir)
	if err != nil || resolved == "" {
		return false
	}
	return sameLocalPluginFile(resolved, candidatePath)
}

func (m *LocalPluginManager) managesAgentFile(it *discoveredLocalPlugin, candidatePath string) bool {
	if it == nil || it.readOnly || it.manifest.Kind != "bridge" || it.manifest.Agent != nil {
		return false
	}
	if strings.TrimSpace(it.manifest.AgentFile) == "" {
		return false
	}
	resolved, err := m.resolveSubSpecPath(it.manifest.AgentFile, it.resolvedDir)
	if err != nil || resolved == "" {
		return false
	}
	return sameLocalPluginFile(resolved, candidatePath)
}

func (m *LocalPluginManager) discover() ([]*discoveredLocalPlugin, []LocalPluginLoadError) {
	var out []*discoveredLocalPlugin
	var errs []LocalPluginLoadError
	byID := map[string]*discoveredLocalPlugin{}

	// 1. Primary registry: ~/.collie/plugins/<id>/plugin.json
	root := m.pluginsRoot()
	if entries, err := os.ReadDir(root); err == nil {
		sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
		for _, ent := range entries {
			name := ent.Name()
			if strings.HasPrefix(name, ".") {
				continue
			}
			entryPath := filepath.Join(root, name)
			lfi, err := os.Lstat(entryPath)
			if err != nil {
				continue
			}
			isSym := lfi.Mode()&os.ModeSymlink != 0
			resolved := entryPath
			if isSym {
				r, err := filepath.EvalSymlinks(entryPath)
				if err != nil {
					errs = append(errs, LocalPluginLoadError{ID: name, Path: m.displayPath(entryPath), Error: "broken symlink: " + err.Error()})
					continue
				}
				resolved = r
			}
			fi, err := os.Stat(resolved)
			if err != nil || !fi.IsDir() {
				continue
			}
			if err := validateLocalPluginID(name); err != nil {
				errs = append(errs, LocalPluginLoadError{ID: name, Path: m.displayPath(entryPath), Error: err.Error()})
				continue
			}
			mfPath := filepath.Join(resolved, "plugin.json")
			mf, permErr, err := loadLocalPluginManifestFile(mfPath, name)
			if err != nil {
				errs = append(errs, LocalPluginLoadError{ID: name, Path: m.displayPath(mfPath), Error: err.Error()})
				continue
			}
			meta := readLocalPluginMeta(resolved)
			it := &discoveredLocalPlugin{
				id:           mf.ID,
				dir:          entryPath,
				resolvedDir:  resolved,
				manifestPath: mfPath,
				manifest:     mf,
				meta:         meta,
				isSymlink:    isSym,
				permError:    permErr,
			}
			byID[it.id] = it
			out = append(out, it)
		}
	}

	// 2. Legacy read-only projection: ~/.collie/providers/*.json
	for _, cp := range discoverLegacyCLIProviders(m.collieDir) {
		id := cp.Name()
		legacyDisp := m.displayPath(cp.sourcePath)
		if existing := byID[id]; existing != nil {
			if !m.managesProviderFile(existing, cp.sourcePath) {
				existing.duplicateWarning = fmt.Sprintf("检测到旧目录存在同名配置 %s，当前以 ~/.collie/plugins/%s/ 为权威视图。", legacyDisp, id)
			}
			continue
		}
		meta := cp.Meta()
		it := &discoveredLocalPlugin{
			id:             id,
			dir:            filepath.Dir(cp.sourcePath),
			resolvedDir:    filepath.Dir(cp.sourcePath),
			manifestPath:   cp.sourcePath,
			readOnly:       true,
			legacySource:   legacyDisp,
			legacyProvider: cp,
			manifest: LocalPluginManifest{
				ID:          id,
				Name:        meta.Name,
				Subtitle:    meta.Subtitle,
				Description: meta.Description,
				Kind:        "provider",
				Version:     "legacy",
				Icon:        "git",
				Manager:     "CLIProvider (" + filepath.Base(cp.sourcePath) + ")",
			},
		}
		byID[id] = it
		out = append(out, it)
	}

	// 3. Legacy read-only projection: ~/.collie/agents/*.json
	legacyAgents := discoverLegacyAgentPlugins(m.collieDir)
	for _, spec := range legacyAgents.Plugins {
		if spec.BuiltinOverride {
			continue
		}
		id := spec.ID
		legacyPath := filepath.Join(m.collieDir, "agents", spec.SourceFile)
		legacyDisp := m.displayPath(legacyPath)
		if existing := byID[id]; existing != nil {
			if !m.managesAgentFile(existing, legacyPath) {
				authDisp := fmt.Sprintf("~/.collie/plugins/%s/", id)
				if existing.readOnly && existing.legacySource != "" {
					authDisp = existing.legacySource
				}
				existing.duplicateWarning = fmt.Sprintf("检测到旧目录存在同名引擎 %s，当前以 %s 为权威视图。", legacyDisp, authDisp)
			}
			continue
		}
		desc := strings.TrimSpace(spec.Description)
		if desc == "" {
			desc = fmt.Sprintf("本机 %s 引擎配置（%s）。", strings.ToUpper(spec.Protocol), spec.Command)
		}
		sub := strings.TrimSpace(spec.Subtitle)
		if sub == "" {
			sub = strings.ToUpper(spec.Protocol) + " · " + spec.Command
		}
		it := &discoveredLocalPlugin{
			id:           id,
			dir:          filepath.Join(m.collieDir, "agents"),
			resolvedDir:  filepath.Join(m.collieDir, "agents"),
			manifestPath: legacyPath,
			readOnly:     true,
			legacySource: legacyDisp,
			legacyAgent:  spec,
			manifest: LocalPluginManifest{
				ID:          id,
				Name:        spec.Label,
				Subtitle:    sub,
				Description: desc,
				Kind:        "bridge",
				Version:     "legacy",
				Icon:        orStr(spec.Icon, "cpu"),
				Manager:     strings.ToUpper(spec.Protocol) + " bridge (" + spec.SourceFile + ")",
			},
		}
		byID[id] = it
		out = append(out, it)
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].readOnly != out[j].readOnly {
			return !out[i].readOnly
		}
		return out[i].id < out[j].id
	})
	return out, errs
}

func (m *LocalPluginManager) findByID(id string) (*discoveredLocalPlugin, error) {
	norm := strings.ToLower(strings.TrimSpace(id))
	if err := validateLocalPluginID(norm); err != nil {
		return nil, err
	}
	items, _ := m.discover()
	for _, it := range items {
		if it.id == norm {
			return it, nil
		}
	}
	return nil, &localPluginNotFoundError{fmt.Sprintf("unknown plugin %q", norm)}
}

// ---------------------------------------------------------------- Status probing & views

// PluginQuotaWindow is one quota window optionally returned inside a local
// plugin's `status_cmd` JSON `quota` block.
type PluginQuotaWindow struct {
	ID           string   `json:"id"`
	Label        string   `json:"label,omitempty"`
	Model        string   `json:"model,omitempty"`
	Models       []string `json:"models,omitempty"`
	RemainingPct *float64 `json:"remaining_pct,omitempty"`
	ResetAt      string   `json:"reset_at,omitempty"`
	ResetsAt     string   `json:"resets_at,omitempty"` // accepted alias for reset_at
	Enforcing    bool     `json:"enforcing,omitempty"`
	Over         bool     `json:"over,omitempty"`
}

// PluginQuotaPool groups related rolling/fixed windows optionally returned by a
// local plugin's `status_cmd` JSON `quota` block.
type PluginQuotaPool struct {
	Group       string              `json:"group,omitempty"`
	Models      []string            `json:"models,omitempty"`
	CompactFull bool                `json:"compact_full,omitempty"`
	Windows     []PluginQuotaWindow `json:"windows,omitempty"`
}

// PluginQuotaPayload is the optional generic `quota` object a local plugin's
// `status_cmd` may include in its stdout JSON so Collie can surface subscription
// or gateway quota limits uniformly in `/api/quota`.
type PluginQuotaPayload struct {
	Kind       string              `json:"kind,omitempty"`
	Name       string              `json:"name,omitempty"`
	Status     string              `json:"status,omitempty"` // "ok" | "degraded" | "optin" | "external" | "error"
	Plan       string              `json:"plan,omitempty"`
	Note       string              `json:"note,omitempty"`
	LinkText   string              `json:"link_text,omitempty"`
	LinkURL    string              `json:"link_url,omitempty"`
	UpdatedAt  string              `json:"updated_at,omitempty"`
	AgentKinds []string            `json:"agent_kinds,omitempty"`
	Pools      []PluginQuotaPool   `json:"pools,omitempty"`
	Windows    []PluginQuotaWindow `json:"windows,omitempty"` // shorthand default pool
}

type statusCmdLaunchJSON struct {
	ContextWindow          int               `json:"context_window,omitempty"`
	ContextWindowCamel     int               `json:"contextWindow,omitempty"`
	AutoCompactWindow      int               `json:"auto_compact_window,omitempty"`
	AutoCompactWindowCamel int               `json:"autoCompactWindow,omitempty"`
	Env                    map[string]string `json:"env,omitempty"`
}

type statusCmdJSON struct {
	State                  string               `json:"state"`
	Summary                string               `json:"summary"`
	PID                    int                  `json:"pid"`
	UptimeSec              int64                `json:"uptime_sec"`
	Version                string               `json:"version"`
	WebURL                 string               `json:"web_url,omitempty"`
	Error                  string               `json:"error"`
	Quota                  *PluginQuotaPayload  `json:"quota,omitempty"`
	ContextWindow          int                  `json:"context_window,omitempty"`
	ContextWindowCamel     int                  `json:"contextWindow,omitempty"`
	AutoCompactWindow      int                  `json:"auto_compact_window,omitempty"`
	AutoCompactWindowCamel int                  `json:"autoCompactWindow,omitempty"`
	Env                    map[string]string    `json:"env,omitempty"`
	Launch                 *statusCmdLaunchJSON `json:"launch,omitempty"`
}

func (s *statusCmdJSON) resolvedContextWindow() contextWindowSpec {
	if s == nil {
		return contextWindowSpec{}
	}
	win := sanitizeContextWindowSpec(
		firstPositive(s.ContextWindow, s.ContextWindowCamel),
		firstPositive(s.AutoCompactWindow, s.AutoCompactWindowCamel),
	)
	if s.Launch != nil {
		lwin := sanitizeContextWindowSpec(
			firstPositive(s.Launch.ContextWindow, s.Launch.ContextWindowCamel),
			firstPositive(s.Launch.AutoCompactWindow, s.Launch.AutoCompactWindowCamel),
		)
		lwin = lwin.mergeFallback(contextWindowFromEnvMap(s.Launch.Env))
		win = win.mergeFallback(lwin)
	}
	win = win.mergeFallback(contextWindowFromEnvMap(s.Env))
	return win
}

func firstRedactedLine(secrets *SecretStore, raw []byte, maxRunes int) string {
	s := redactPluginText(secrets, string(raw))
	for _, ln := range strings.Split(s, "\n") {
		ln = strings.TrimSpace(ln)
		if ln != "" {
			return clipWorkerSummaryRunes(ln, maxRunes)
		}
	}
	return ""
}

func mapRawStatusState(raw string, fallback string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "running", "ready", "ok", "connected", "active":
		return "connected"
	case "stopped", "disabled", "inactive", "off":
		return "disabled"
	case "starting", "stopping", "connecting", "pending":
		return "connecting"
	case "error", "failed", "degraded":
		return "error"
	case "unconfigured":
		return "unconfigured"
	default:
		return fallback
	}
}

func formatDurationBrief(sec int64) string {
	if sec < 60 {
		return fmt.Sprintf("%ds", sec)
	}
	if sec < 3600 {
		return fmt.Sprintf("%dm", sec/60)
	}
	if sec < 86400 {
		return fmt.Sprintf("%dh", sec/3600)
	}
	return fmt.Sprintf("%dd", sec/86400)
}

func (m *LocalPluginManager) canceledProbe(ctx context.Context, it *discoveredLocalPlugin) cachedPluginProbe {
	err := ctx.Err()
	msg := ""
	if err != nil {
		msg = redactPluginText(m.secrets, err.Error())
	}
	return cachedPluginProbe{
		state:    "error",
		rawState: "error",
		enabled:  !it.meta.Disabled,
		summary:  "状态检测已取消",
		errMsg:   msg,
		timedOut: errors.Is(err, context.DeadlineExceeded),
	}
}

func (m *LocalPluginManager) waitProbeFlight(ctx context.Context, it *discoveredLocalPlugin, fl *pluginProbeFlight) cachedPluginProbe {
	select {
	case <-fl.done:
		return fl.res
	case <-ctx.Done():
		return m.canceledProbe(ctx, it)
	}
}

func isTransientTimeoutProbe(res cachedPluginProbe) bool {
	return res.timedOut && res.state == "error" && !res.hasExplicitErrJSON
}

func (m *LocalPluginManager) finishProbeFlight(id string, fl *pluginProbeFlight, startGen uint64, res cachedPluginProbe, storeInCache bool) bool {
	stateChanged := false
	m.mu.Lock()
	m.ensureProbeStateLocked()
	if m.probeFlights[id] == fl {
		delete(m.probeFlights, id)
	}
	finalRes := res
	if storeInCache && m.currentProbeGenLocked(id) == startGen {
		prev, hadPrev := m.probeCache[id]
		if isTransientTimeoutProbe(res) {
			if fl.swr && hadPrev && prev.state == "connected" {
				nextCount := prev.consecutiveTimeouts + 1
				if nextCount < localPluginSWRTimeoutThreshold {
					// Preserve previous healthy connected cache on isolated SWR timeout
					// so a single transient timeout does not flash the card red.
					preserved := prev
					preserved.at = res.at
					preserved.consecutiveTimeouts = nextCount
					finalRes = preserved
					log.Printf("plugin probe transient timeout id=%s streak=%d/%d (keeping healthy cache)",
						id, nextCount, localPluginSWRTimeoutThreshold)
				} else {
					finalRes.consecutiveTimeouts = nextCount
				}
			} else if hadPrev {
				finalRes.consecutiveTimeouts = prev.consecutiveTimeouts + 1
			} else {
				finalRes.consecutiveTimeouts = 1
			}
		} else {
			finalRes.consecutiveTimeouts = 0
		}
		if !hadPrev || prev.state != finalRes.state {
			stateChanged = true
		}
		m.probeCache[id] = finalRes
		if finalRes.state == "error" && isTransientTimeoutProbe(finalRes) {
			m.scheduleSelfHealLocked(id)
		} else {
			m.cancelSelfHealLocked(id)
		}
	}
	fl.res = finalRes
	close(fl.done)
	m.mu.Unlock()
	return stateChanged
}

func (m *LocalPluginManager) effectiveSelfHealMaxAttempts() int {
	m.mu.Lock()
	n := m.selfHealMaxAttempts
	m.mu.Unlock()
	if n > 0 {
		return n
	}
	return localPluginSelfHealMaxAttempts
}

func (m *LocalPluginManager) nextSelfHealDelay(id string, attempt int) time.Duration {
	m.mu.Lock()
	sched := m.selfHealSchedule
	jitter := m.selfHealJitter
	m.mu.Unlock()
	if len(sched) == 0 {
		sched = defaultLocalPluginSelfHealSchedule
	}
	idx := attempt
	if idx < 0 {
		idx = 0
	}
	if idx >= len(sched) {
		idx = len(sched) - 1
	}
	base := sched[idx]
	if base <= 0 {
		base = time.Millisecond
	}
	if jitter <= 0 {
		return base
	}
	// Deterministic per-plugin stagger in [0, base*jitter] using FNV-1a so
	// sibling plugins that timed out together wake up spread out.
	h := uint32(2166136261)
	for i := 0; i < len(id); i++ {
		h ^= uint32(id[i])
		h *= 16777619
	}
	h ^= uint32(attempt + 1)
	h *= 16777619
	extra := time.Duration((float64(h%1000) / 1000.0) * float64(base) * jitter)
	return base + extra
}

func (m *LocalPluginManager) cancelSelfHealLocked(id string) {
	if sh := m.selfHeals[id]; sh != nil {
		if sh.cancel != nil {
			sh.cancel()
		}
		delete(m.selfHeals, id)
	}
}

func (m *LocalPluginManager) cancelAllSelfHealsLocked() {
	for id, sh := range m.selfHeals {
		if sh != nil && sh.cancel != nil {
			sh.cancel()
		}
		delete(m.selfHeals, id)
	}
}

// scheduleSelfHealLocked ensures at most one staggered background backoff
// self-heal goroutine is active for a plugin that entered error via transient
// timeout. Only runs when bound to a Hub lifecycle context via StartWarmup.
func (m *LocalPluginManager) scheduleSelfHealLocked(id string) {
	if id == "" || m.bgCtx == nil || m.bgCtx.Err() != nil {
		return
	}
	m.ensureProbeStateLocked()
	if m.selfHeals[id] != nil {
		return
	}
	healCtx, cancel := context.WithCancel(m.bgCtx)
	heal := &pluginSelfHeal{cancel: cancel}
	m.selfHeals[id] = heal
	m.bgWG.Add(1)
	go m.runSelfHeal(id, heal, healCtx)
}

func (m *LocalPluginManager) runSelfHeal(id string, heal *pluginSelfHeal, healCtx context.Context) {
	defer m.bgWG.Done()
	defer func() {
		heal.cancel()
		m.mu.Lock()
		if m.selfHeals[id] == heal {
			delete(m.selfHeals, id)
		}
		m.mu.Unlock()
	}()

	maxAttempts := m.effectiveSelfHealMaxAttempts()
	for attempt := 0; attempt < maxAttempts; attempt++ {
		wait := m.nextSelfHealDelay(id, attempt)
		timer := time.NewTimer(wait)
		select {
		case <-healCtx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		if healCtx.Err() != nil {
			return
		}

		it, err := m.findByID(id)
		if err != nil || it == nil || it.meta.Disabled || it.permError != "" {
			return
		}

		m.mu.Lock()
		m.ensureProbeStateLocked()
		if m.selfHeals[id] != heal || healCtx.Err() != nil {
			m.mu.Unlock()
			return
		}
		if cached, ok := m.probeCache[id]; ok && (!isTransientTimeoutProbe(cached) || cached.state != "error") {
			m.mu.Unlock()
			return
		}
		if fl := m.probeFlights[id]; fl != nil {
			m.mu.Unlock()
			select {
			case <-fl.done:
			case <-healCtx.Done():
				return
			}
			if !isTransientTimeoutProbe(fl.res) || fl.res.state != "error" {
				return
			}
			continue
		}
		fl := &pluginProbeFlight{done: make(chan struct{}), forced: false, swr: false, selfHeal: true}
		m.probeFlights[id] = fl
		startGen := m.currentProbeGenLocked(id)
		m.bgWG.Add(1)
		go m.executeProbeFlight(it, fl, startGen, true)
		m.mu.Unlock()

		select {
		case <-fl.done:
		case <-healCtx.Done():
			return
		}
		if !isTransientTimeoutProbe(fl.res) || fl.res.state != "error" {
			if fl.res.state == "connected" {
				log.Printf("plugin self-heal recovered id=%s state=%s attempt=%d", id, fl.res.state, attempt+1)
			}
			return
		}
	}
	log.Printf("plugin self-heal stopped after max attempts id=%s attempts=%d", id, maxAttempts)
}

func (m *LocalPluginManager) executeProbeFlight(it *discoveredLocalPlugin, fl *pluginProbeFlight, startGen uint64, notifyOnChange bool) {
	defer m.bgWG.Done()
	m.mu.Lock()
	m.ensureProbeStateLocked()
	baseCtx := m.backgroundCtxLocked()
	sem := m.probeSem
	swrSem := m.swrProbeSem
	runFn := m.runProbeFn
	m.mu.Unlock()
	if runFn == nil {
		runFn = m.runProbe
	}

	// Throttle background SWR and self-heal probes to avoid cold-start CPU
	// thundering herds while keeping deadlines strictly post-acquisition.
	if (fl.swr || fl.selfHeal) && swrSem != nil {
		select {
		case swrSem <- struct{}{}:
			defer func() { <-swrSem }()
		case <-baseCtx.Done():
			res := m.canceledProbe(baseCtx, it)
			res.at = time.Now()
			m.finishProbeFlight(it.id, fl, startGen, res, false)
			return
		}
	}

	// Acquire probeSem before creating the per-probe deadline context so queued
	// plugins never lose timeout budget while waiting on slower sibling probes.
	select {
	case sem <- struct{}{}:
		defer func() { <-sem }()
	case <-baseCtx.Done():
		res := m.canceledProbe(baseCtx, it)
		res.at = time.Now()
		m.finishProbeFlight(it.id, fl, startGen, res, false)
		return
	}

	statusTimeout := effectiveStatusTimeout(&it.manifest)
	runAttempt := func() cachedPluginProbe {
		probeCtx, cancel := context.WithTimeout(baseCtx, statusTimeout+2*time.Second)
		defer cancel()
		return runFn(probeCtx, it)
	}

	res := runAttempt()
	if fl.forced && isTransientTimeoutProbe(res) && baseCtx.Err() == nil {
		log.Printf("plugin probe retry id=%s timeout=%s attempt=1", it.id, statusTimeout)
		if delay := m.effectiveForceRetryBackoff(); delay > 0 {
			timer := time.NewTimer(delay)
			select {
			case <-timer.C:
			case <-baseCtx.Done():
				timer.Stop()
			}
		}
		if baseCtx.Err() == nil {
			res = runAttempt()
		}
	}

	// Record cache timestamp AFTER runProbe finishes so probe latency never consumes TTL.
	res.at = time.Now()
	m.annotateProbeQuotaMeta(it, &res)

	storeInCache := baseCtx.Err() == nil
	stateChanged := m.finishProbeFlight(it.id, fl, startGen, res, storeInCache)
	if notifyOnChange && stateChanged && baseCtx.Err() == nil {
		m.refreshSummaryIfChanged()
	}
}

func (m *LocalPluginManager) probeOne(ctx context.Context, it *discoveredLocalPlugin, refresh bool) cachedPluginProbe {
	ttl := m.effectiveProbeTTL()
	now := time.Now()

	m.mu.Lock()
	m.ensureProbeStateLocked()
	if !refresh {
		if c, ok := m.probeCache[it.id]; ok {
			if now.Sub(c.at) < ttl {
				m.mu.Unlock()
				return c
			}
			// Stale-While-Revalidate: return cached value immediately and deduplicate
			// background refresh per plugin ID so concurrent callers never stampede probes.
			if m.probeFlights[it.id] == nil && m.backgroundCtxLocked().Err() == nil {
				fl := &pluginProbeFlight{done: make(chan struct{}), forced: false, swr: true}
				m.probeFlights[it.id] = fl
				startGen := m.currentProbeGenLocked(it.id)
				m.bgWG.Add(1)
				go m.executeProbeFlight(it, fl, startGen, true)
			}
			m.mu.Unlock()
			return c
		}
		if fl := m.probeFlights[it.id]; fl != nil {
			m.mu.Unlock()
			return m.waitProbeFlight(ctx, it, fl)
		}
		if ctx.Err() != nil {
			m.mu.Unlock()
			return m.canceledProbe(ctx, it)
		}
		fl := &pluginProbeFlight{done: make(chan struct{}), forced: false}
		m.probeFlights[it.id] = fl
		startGen := m.currentProbeGenLocked(it.id)
		m.bgWG.Add(1)
		go m.executeProbeFlight(it, fl, startGen, false)
		m.mu.Unlock()
		return m.waitProbeFlight(ctx, it, fl)
	}

	// Explicit refresh=1: never return stale cache; coalesce concurrent forced refreshes
	// and supersede any older non-forced background SWR flight.
	if fl := m.probeFlights[it.id]; fl != nil && fl.forced {
		m.mu.Unlock()
		return m.waitProbeFlight(ctx, it, fl)
	}
	if ctx.Err() != nil {
		m.mu.Unlock()
		return m.canceledProbe(ctx, it)
	}
	m.cancelSelfHealLocked(it.id)
	if m.probeFlights[it.id] != nil {
		m.probeGen[it.id]++
	}
	fl := &pluginProbeFlight{done: make(chan struct{}), forced: true}
	m.probeFlights[it.id] = fl
	startGen := m.currentProbeGenLocked(it.id)
	m.bgWG.Add(1)
	go m.executeProbeFlight(it, fl, startGen, false)
	m.mu.Unlock()
	return m.waitProbeFlight(ctx, it, fl)
}

func (m *LocalPluginManager) runProbe(ctx context.Context, it *discoveredLocalPlugin) cachedPluginProbe {
	if it.permError != "" {
		return cachedPluginProbe{
			state:    "error",
			rawState: "error",
			enabled:  !it.meta.Disabled,
			summary:  "文件权限不安全，需 chmod go-w",
			errMsg:   redactPluginText(m.secrets, it.permError),
		}
	}

	// Legacy read-only provider projection
	if it.readOnly && it.legacyProvider != nil {
		if m.integrations != nil {
			if iv, ok := m.integrations.View(it.id); ok {
				st := string(iv.Health.State)
				if st == "" {
					st = "unconfigured"
				}
				sum := iv.Health.Detail
				if st == "error" && iv.Health.LastError != "" {
					sum = iv.Health.LastError
				}
				if sum == "" {
					sum = it.legacySource
				}
				return cachedPluginProbe{
					state:    st,
					rawState: st,
					enabled:  iv.Enabled,
					summary:  clipWorkerSummaryRunes(redactPluginText(m.secrets, sum), 80),
					errMsg:   redactPluginText(m.secrets, iv.Health.LastError),
				}
			}
		}
		if len(it.legacyProvider.spec.Probe.Cmd) > 0 {
			if bin := resolvePluginCommand(it.legacyProvider.spec.Probe.Cmd[0], m.home); bin != "" {
				return cachedPluginProbe{state: "connected", rawState: "ready", enabled: true, summary: it.legacySource}
			}
		}
		return cachedPluginProbe{state: "error", rawState: "error", enabled: false, summary: "未找到 CLI 可执行文件", errMsg: "无法在 PATH 中定位 " + it.legacyProvider.spec.Probe.Cmd[0]}
	}

	// Legacy read-only agent bridge projection
	if it.readOnly && it.legacyAgent != nil {
		bin := resolvePluginCommand(it.legacyAgent.Command, m.home)
		if bin != "" {
			return cachedPluginProbe{
				state:    "connected",
				rawState: "ready",
				enabled:  true,
				summary:  fmt.Sprintf("%s · %s", strings.ToUpper(it.legacyAgent.Protocol), it.legacyAgent.Command),
			}
		}
		return cachedPluginProbe{
			state:    "error",
			rawState: "error",
			enabled:  true,
			summary:  "未找到可执行文件 " + it.legacyAgent.Command,
			errMsg:   fmt.Sprintf("无法在 PATH 或指定路径定位可执行文件 %q", it.legacyAgent.Command),
		}
	}

	statusCmd, startCmd, stopCmd, _, _ := m.effectiveCommands(&it.manifest)

	// Disabled non-service plugin (or service without status_cmd explicitly disabled)
	if it.meta.Disabled && len(startCmd) == 0 && len(stopCmd) == 0 {
		return cachedPluginProbe{
			state:    "disabled",
			rawState: "stopped",
			enabled:  false,
			summary:  "已停用",
		}
	}

	// Execute status_cmd when declared.
	if len(statusCmd) > 0 {
		statusTimeout := effectiveStatusTimeout(&it.manifest)
		stdout, stderr, exitCode, err := m.runPluginCmd(ctx, it, statusCmd, statusTimeout, nil)
		trimmed := bytes.TrimSpace(stdout)
		var parsed statusCmdJSON
		hasJSON := false
		if len(trimmed) > 0 && trimmed[0] == '{' {
			if json.Unmarshal(trimmed, &parsed) == nil {
				hasJSON = true
			}
		}
		var state, rawState string
		switch {
		case err == nil && exitCode == 0:
			state, rawState = "connected", "running"
		case exitCode == 3:
			state, rawState = "disabled", "stopped"
		default:
			state, rawState = "error", "error"
		}
		if hasJSON && strings.TrimSpace(parsed.State) != "" {
			rawState = strings.TrimSpace(parsed.State)
			state = mapRawStatusState(rawState, state)
		}
		summary := ""
		errMsg := ""
		if hasJSON {
			summary = redactPluginText(m.secrets, strings.TrimSpace(parsed.Summary))
			errMsg = redactPluginText(m.secrets, strings.TrimSpace(parsed.Error))
		}
		if summary == "" && state != "error" {
			summary = firstRedactedLine(m.secrets, stdout, 80)
		}
		if state == "error" && errMsg == "" {
			errMsg = firstRedactedLine(m.secrets, stderr, 180)
			if errMsg == "" {
				errMsg = firstRedactedLine(m.secrets, stdout, 180)
			}
			if errMsg == "" && err != nil {
				errMsg = redactPluginText(m.secrets, err.Error())
			}
		}
		if summary == "" {
			switch state {
			case "connected":
				if parsed.PID > 0 && parsed.UptimeSec > 0 {
					summary = fmt.Sprintf("PID %d · 运行 %s", parsed.PID, formatDurationBrief(parsed.UptimeSec))
				} else if parsed.PID > 0 {
					summary = fmt.Sprintf("PID %d", parsed.PID)
				} else {
					summary = "运行正常"
				}
			case "disabled":
				summary = "已停止"
			case "error":
				summary = clipWorkerSummaryRunes(orStr(errMsg, fmt.Sprintf("status_cmd 退出码 %d", exitCode)), 80)
			default:
				summary = state
			}
		}
		webURL := ""
		if hasJSON && strings.TrimSpace(parsed.WebURL) != "" {
			if clean, uerr := validatePluginWebURL(parsed.WebURL); uerr == nil {
				webURL = clean
			}
		}
		hasExplicitErrJSON := hasJSON && (strings.TrimSpace(parsed.Error) != "" || mapRawStatusState(parsed.State, "") == "error")
		timedOut := err != nil && (errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) || strings.Contains(strings.ToLower(err.Error()), "timed out"))
		var statusWin contextWindowSpec
		if hasJSON {
			statusWin = parsed.resolvedContextWindow()
		}
		return cachedPluginProbe{
			state:              state,
			rawState:           rawState,
			enabled:            state == "connected" || (state == "error" && !it.meta.Disabled),
			summary:            clipWorkerSummaryRunes(summary, 80),
			errMsg:             errMsg,
			pid:                parsed.PID,
			uptimeSec:          parsed.UptimeSec,
			version:            strings.TrimSpace(parsed.Version),
			webURL:             webURL,
			timedOut:           timedOut,
			hasExplicitErrJSON: hasExplicitErrJSON,
			quota:              parsed.Quota,
			contextWindow:      statusWin.ContextWindow,
			autoCompactWindow:  statusWin.AutoCompactWindow,
		}
	}

	// Fallbacks when status_cmd is omitted.
	if it.meta.Disabled {
		sum := "已停用"
		if it.manifest.Kind == "service" {
			sum = "已停止"
		}
		return cachedPluginProbe{state: "disabled", rawState: "stopped", enabled: false, summary: sum}
	}
	switch it.manifest.Kind {
	case "provider":
		if m.integrations != nil {
			if iv, ok := m.integrations.View(it.id); ok {
				st := string(iv.Health.State)
				if st == "" {
					st = "unconfigured"
				}
				return cachedPluginProbe{
					state:    st,
					rawState: st,
					enabled:  iv.Enabled,
					summary:  orStr(redactPluginText(m.secrets, iv.Health.Detail), "CLI 代码源插件"),
					errMsg:   redactPluginText(m.secrets, iv.Health.LastError),
				}
			}
		}
		if cp, err := m.loadProviderSpec(it); err == nil && cp != nil && len(cp.spec.Probe.Cmd) > 0 {
			if resolvePluginCommand(cp.spec.Probe.Cmd[0], m.home) != "" {
				return cachedPluginProbe{state: "connected", rawState: "ready", enabled: true, summary: "CLI 就绪 · " + cp.spec.Probe.Cmd[0]}
			}
			return cachedPluginProbe{state: "error", rawState: "error", enabled: true, summary: "未找到 " + cp.spec.Probe.Cmd[0], errMsg: "未找到 CLI 可执行文件 " + cp.spec.Probe.Cmd[0]}
		}
		return cachedPluginProbe{state: "connected", rawState: "ready", enabled: true, summary: "已就绪"}

	case "bridge":
		if spec, err := m.loadAgentSpec(it); err == nil && spec != nil {
			if resolvePluginCommand(spec.Command, m.home) != "" {
				return cachedPluginProbe{state: "connected", rawState: "ready", enabled: true, summary: fmt.Sprintf("%s · %s", strings.ToUpper(spec.Protocol), spec.Command)}
			}
			return cachedPluginProbe{state: "error", rawState: "error", enabled: true, summary: "未找到 " + spec.Command, errMsg: "无法定位可执行文件 " + spec.Command}
		}
		return cachedPluginProbe{state: "connected", rawState: "ready", enabled: true, summary: "桥接已就绪"}

	default:
		return cachedPluginProbe{state: "unconfigured", rawState: "stopped", enabled: false, summary: "已安装 · 未声明 status_cmd"}
	}
}

func inferPluginManager(it *discoveredLocalPlugin, startCmd []string) string {
	if s := strings.TrimSpace(it.manifest.Manager); s != "" {
		return s
	}
	if len(startCmd) > 0 {
		base := filepath.Base(startCmd[0])
		switch base {
		case "systemctl":
			unit := startCmd[len(startCmd)-1]
			return "systemd --user (" + unit + ")"
		case "launchctl":
			return "launchd (" + startCmd[len(startCmd)-1] + ")"
		default:
			return base
		}
	}
	switch it.manifest.Kind {
	case "provider":
		if it.manifest.ProviderFile != "" {
			return "CLIProvider (" + filepath.Base(it.manifest.ProviderFile) + ")"
		}
		return "CLIProvider"
	case "bridge":
		if it.manifest.AgentFile != "" {
			return "ACP/TUI bridge (" + filepath.Base(it.manifest.AgentFile) + ")"
		}
		return "ACP/TUI bridge"
	default:
		return "local command"
	}
}

func (m *LocalPluginManager) buildView(it *discoveredLocalPlugin, probe cachedPluginProbe) LocalPluginView {
	_, startCmd, stopCmd, restartCmd, logsSpec := m.effectiveCommands(&it.manifest)
	hasStart := !it.readOnly && len(startCmd) > 0
	hasStop := !it.readOnly && len(stopCmd) > 0
	hasRestart := !it.readOnly && (len(restartCmd) > 0 || (hasStart && hasStop))
	hasToggle := !it.readOnly && (hasStart && hasStop || it.manifest.Kind != "service")
	hasLogs := !it.readOnly && logsSpec != nil
	_, _, _, hasUpdate := resolvePluginUpdateSource(it)
	hasConfig := !it.readOnly && len(it.manifest.ConfigSchema) > 0

	cfgPath := ""
	if !it.readOnly {
		if p, err := m.resolveConfigPath(it); err == nil {
			cfgPath = m.displayPath(p)
		}
	} else {
		cfgPath = it.legacySource
	}

	logSrc := ""
	if logsSpec != nil {
		if logsSpec.Type == "file" {
			logSrc = m.displayPath(m.resolvePlaceholderPath(logsSpec.Path, it.resolvedDir, ""))
		} else if len(logsSpec.Cmd) > 0 {
			logSrc = strings.Join(logsSpec.Cmd, " ")
		}
	}

	sourceDisp := ""
	srcType := strings.TrimSpace(it.meta.SourceType)
	if it.readOnly {
		sourceDisp = it.legacySource
	} else if strings.TrimSpace(it.meta.Source) != "" {
		if srcType == "" {
			srcType = inferPluginSourceType(it.meta.Source)
		}
		dispSrc := m.displaySource(it.meta.Source, srcType)
		sourceDisp = dispSrc
		if it.meta.Ref != "" && it.meta.Commit != "" {
			sourceDisp = fmt.Sprintf("%s (%s@%s)", dispSrc, it.meta.Ref, it.meta.Commit)
		} else if it.meta.Commit != "" {
			sourceDisp = fmt.Sprintf("%s (%s)", dispSrc, it.meta.Commit)
		} else if it.meta.Ref != "" {
			sourceDisp = fmt.Sprintf("%s (%s)", dispSrc, it.meta.Ref)
		}
	} else if it.isSymlink {
		sourceDisp = m.displayPath(it.resolvedDir) + " (symlink)"
	} else {
		sourceDisp = m.displayPath(it.dir)
	}

	ver := it.manifest.Version
	if probe.version != "" && ver != "legacy" {
		ver = probe.version
	}

	registeredForge := false
	if it.manifest.Kind == "provider" && m.integrations != nil {
		registeredForge = m.integrations.Adapter(it.id) != nil
	}

	cmds := m.collectPreviewCommands(&it.manifest)
	if len(cmds) == 0 {
		cmds = nil
	}

	webURL := m.effectiveWebURL(it, probe)
	webProxyURL := pluginWebProxyURL(it.id, webURL)

	return LocalPluginView{
		SchemaVersion:    it.manifest.SchemaVersion,
		ID:               it.id,
		Name:             it.manifest.Name,
		Subtitle:         it.manifest.Subtitle,
		Description:      it.manifest.Description,
		Kind:             it.manifest.Kind,
		Version:          ver,
		MinCollieVersion: it.manifest.MinCollieVersion,
		Icon:             orStr(it.manifest.Icon, defaultIconForKind(it.manifest.Kind)),
		Author:           it.manifest.Author,
		License:          it.manifest.License,
		Repository:       it.manifest.Repository,
		WebURL:           webURL,
		WebProxyURL:      webProxyURL,
		Keywords:         slices.Clone(it.manifest.Keywords),
		Requires:         it.manifest.Requires,
		Permissions:      it.manifest.Permissions,
		Commands:         cmds,
		Enabled:          probe.enabled,
		State:            orStr(probe.state, "unconfigured"),
		RawState:         probe.rawState,
		Summary:          probe.summary,
		Error:            probe.errMsg,
		PID:              probe.pid,
		UptimeSec:        probe.uptimeSec,
		InstallDir:       m.displayPath(it.dir),
		Source:           sourceDisp,
		SourceType:       srcType,
		SourceRef:        it.meta.Ref,
		SourceCommit:     it.meta.Commit,
		SourceSubpath:    it.meta.Subpath,
		SourceRepoURL:    it.meta.RepoURL,
		Manager:          inferPluginManager(it, startCmd),
		ConfigPath:       cfgPath,
		LogSource:        logSrc,
		ReadOnly:         it.readOnly,
		LegacySource:     it.legacySource,
		DuplicateWarning: it.duplicateWarning,
		RegisteredForge:  registeredForge,
		Capabilities: LocalPluginCapabilities{
			Start:     hasStart,
			Stop:      hasStop,
			Restart:   hasRestart,
			Check:     true,
			Logs:      hasLogs,
			Config:    hasConfig,
			Update:    hasUpdate,
			Uninstall: !it.readOnly,
			Toggle:    hasToggle,
		},
		ConfigSchema: it.manifest.ConfigSchema,
		UpdatedAt:    it.meta.UpdatedAt,
	}
}

// List scans all local plugins + legacy projections and probes their status concurrently.
func (m *LocalPluginManager) List(ctx context.Context, refresh bool) LocalPluginsListResponse {
	items, errs := m.discover()
	if errs == nil {
		errs = []LocalPluginLoadError{}
	}
	views := make([]LocalPluginView, len(items))
	sem := make(chan struct{}, localPluginProbeConcurrency)
	var wg sync.WaitGroup
	for i, it := range items {
		wg.Add(1)
		go func(idx int, item *discoveredLocalPlugin) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			probe := m.probeOne(ctx, item, refresh)
			views[idx] = m.buildView(item, probe)
		}(i, it)
	}
	wg.Wait()

	var sum LocalPluginsSummary
	sum.Total = len(views)
	for _, v := range views {
		switch v.State {
		case "connected":
			sum.Running++
		case "error":
			sum.Error++
		default:
			sum.Stopped++
		}
	}
	sum.Error += len(errs)

	if ctx.Err() == nil {
		m.mu.Lock()
		prev := m.lastSummary
		had := m.hasSummary
		m.lastSummary = sum
		m.hasSummary = true
		m.mu.Unlock()
		if !had || prev != sum {
			m.notifyChanged()
		}
	}

	return LocalPluginsListResponse{
		Plugins: views,
		Errors:  errs,
		Summary: sum,
	}
}

// ---------------------------------------------------------------- Action (start / stop / restart / check)

func (m *LocalPluginManager) Action(ctx context.Context, id, action string) (LocalPluginView, string, error) {
	action = strings.ToLower(strings.TrimSpace(action))
	if action != "start" && action != "stop" && action != "restart" && action != "check" && action != "enable" && action != "disable" {
		return LocalPluginView{}, "", &localPluginBadRequestError{fmt.Sprintf("unsupported action %q", action)}
	}
	it, err := m.findByID(id)
	if err != nil {
		return LocalPluginView{}, "", err
	}
	lk := m.lockFor(it.id)
	lk.Lock()
	defer lk.Unlock()

	if it.readOnly && action != "check" {
		return LocalPluginView{}, "", &localPluginConflictError{fmt.Sprintf("plugin %q is a read-only projection of %s; only check is supported", it.id, it.legacySource)}
	}
	if it.permError != "" {
		return LocalPluginView{}, "", &localPluginBadRequestError{it.permError}
	}

	_, startCmd, stopCmd, restartCmd, _ := m.effectiveCommands(&it.manifest)
	var outLines []string

	runStep := func(argv []string) error {
		stdout, stderr, _, rerr := m.runPluginCmd(ctx, it, argv, localPluginActionTimeout, nil)
		if s := firstRedactedLine(m.secrets, stdout, 160); s != "" {
			outLines = append(outLines, s)
		}
		if rerr != nil {
			errTxt := firstRedactedLine(m.secrets, stderr, 180)
			if errTxt == "" {
				errTxt = redactPluginText(m.secrets, rerr.Error())
			}
			return errors.New(errTxt)
		}
		return nil
	}

	switch action {
	case "start":
		if len(startCmd) > 0 {
			if err := runStep(startCmd); err != nil {
				return LocalPluginView{}, strings.Join(outLines, "\n"), err
			}
		} else if it.manifest.Kind == "service" {
			return LocalPluginView{}, "", &localPluginBadRequestError{"plugin does not declare start_cmd"}
		}
		if !it.readOnly {
			it.meta.Disabled = false
			_ = writeLocalPluginMeta(it.resolvedDir, it.meta)
			m.syncProviderRegistration(it)
		}

	case "stop":
		if len(stopCmd) > 0 {
			if err := runStep(stopCmd); err != nil {
				return LocalPluginView{}, strings.Join(outLines, "\n"), err
			}
		} else if it.manifest.Kind == "service" {
			return LocalPluginView{}, "", &localPluginBadRequestError{"plugin does not declare stop_cmd"}
		}
		if !it.readOnly {
			it.meta.Disabled = true
			_ = writeLocalPluginMeta(it.resolvedDir, it.meta)
			m.syncProviderRegistration(it)
		}

	case "restart":
		if len(restartCmd) > 0 {
			if err := runStep(restartCmd); err != nil {
				return LocalPluginView{}, strings.Join(outLines, "\n"), err
			}
		} else if len(stopCmd) > 0 && len(startCmd) > 0 {
			if err := runStep(stopCmd); err != nil {
				return LocalPluginView{}, strings.Join(outLines, "\n"), err
			}
			if err := runStep(startCmd); err != nil {
				return LocalPluginView{}, strings.Join(outLines, "\n"), err
			}
		} else if it.manifest.Kind == "service" {
			return LocalPluginView{}, "", &localPluginBadRequestError{"plugin does not declare restart_cmd or stop_cmd+start_cmd"}
		} else if !it.readOnly {
			it.meta.Disabled = false
			_ = writeLocalPluginMeta(it.resolvedDir, it.meta)
			m.syncProviderRegistration(it)
		}

	case "enable":
		if len(startCmd) > 0 {
			if err := runStep(startCmd); err != nil {
				return LocalPluginView{}, strings.Join(outLines, "\n"), err
			}
		}
		if !it.readOnly {
			it.meta.Disabled = false
			_ = writeLocalPluginMeta(it.resolvedDir, it.meta)
			m.syncProviderRegistration(it)
		}

	case "disable":
		if len(stopCmd) > 0 {
			if err := runStep(stopCmd); err != nil {
				return LocalPluginView{}, strings.Join(outLines, "\n"), err
			}
		}
		if !it.readOnly {
			it.meta.Disabled = true
			_ = writeLocalPluginMeta(it.resolvedDir, it.meta)
			m.syncProviderRegistration(it)
		}

	case "check":
		// Just force a fresh status probe below.
	}

	m.invalidateCache(it.id)
	probe := m.probeOne(ctx, it, true)
	view := m.buildView(it, probe)
	m.refreshSummaryAsync(ctx)
	return view, redactPluginText(m.secrets, strings.Join(outLines, "\n")), nil
}

func (m *LocalPluginManager) refreshSummaryAsync(_ context.Context) {
	m.recomputeSummary(true)
}

func (m *LocalPluginManager) refreshSummaryIfChanged() {
	m.recomputeSummary(false)
}

func (m *LocalPluginManager) recomputeSummary(alwaysNotify bool) {
	// Update cached summary based on current probe cache + discovery without blocking.
	items, errs := m.discover()
	var sum LocalPluginsSummary
	sum.Total = len(items)
	m.mu.Lock()
	for _, it := range items {
		if it.permError != "" {
			sum.Error++
			continue
		}
		if p, ok := m.probeCache[it.id]; ok {
			switch p.state {
			case "connected":
				sum.Running++
			case "error":
				sum.Error++
			default:
				sum.Stopped++
			}
		} else {
			sum.Stopped++
		}
	}
	sum.Error += len(errs)
	prev := m.lastSummary
	had := m.hasSummary
	m.lastSummary = sum
	m.hasSummary = true
	m.mu.Unlock()
	if alwaysNotify || !had || prev != sum {
		m.notifyChanged()
	}
}

// ---------------------------------------------------------------- Config read / write

func (m *LocalPluginManager) readJSONMapFile(path string) map[string]any {
	raw, err := os.ReadFile(path)
	if err != nil {
		return map[string]any{}
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil || out == nil {
		return map[string]any{}
	}
	return out
}

func (m *LocalPluginManager) GetConfig(id string) (LocalPluginConfigResponse, error) {
	it, err := m.findByID(id)
	if err != nil {
		return LocalPluginConfigResponse{}, err
	}
	if it.readOnly {
		return LocalPluginConfigResponse{
			Schema:     []LocalPluginField{},
			Values:     map[string]any{},
			SecretSet:  map[string]bool{},
			ConfigPath: it.legacySource,
		}, nil
	}
	cfgPath, err := m.resolveConfigPath(it)
	if err != nil {
		return LocalPluginConfigResponse{}, err
	}
	rawCfg := m.readJSONMapFile(cfgPath)

	var agentEnv map[string]string
	if it.manifest.Kind == "bridge" {
		if spec, err := m.loadAgentSpec(it); err == nil && spec != nil {
			agentEnv = spec.Env
		}
	}

	values := map[string]any{}
	secretSet := map[string]bool{}
	ns := m.secretNamespace(it.id)
	for _, f := range it.manifest.ConfigSchema {
		if f.Type == "secret" {
			secretSet[f.Key] = m.secrets != nil && m.secrets.HasKey(ns, f.Key)
			continue
		}
		if f.Target == "agent_env" {
			if v, ok := agentEnv[f.Key]; ok {
				values[f.Key] = v
			} else if f.Default != nil {
				values[f.Key] = f.Default
			} else {
				values[f.Key] = ""
			}
			continue
		}
		if v, ok := rawCfg[f.Key]; ok {
			values[f.Key] = v
		} else if f.Default != nil {
			values[f.Key] = f.Default
		} else {
			switch f.Type {
			case "boolean":
				values[f.Key] = false
			case "string_list":
				values[f.Key] = []string{}
			default:
				values[f.Key] = ""
			}
		}
	}
	schema := it.manifest.ConfigSchema
	if schema == nil {
		schema = []LocalPluginField{}
	}
	return LocalPluginConfigResponse{
		Schema:     schema,
		Values:     values,
		SecretSet:  secretSet,
		ConfigPath: m.displayPath(cfgPath),
	}, nil
}

func coerceSchemaValue(f LocalPluginField, raw any) (any, error) {
	switch f.Type {
	case "boolean":
		b, ok := raw.(bool)
		if !ok {
			return nil, fmt.Errorf("field %q must be boolean", f.Key)
		}
		return b, nil
	case "number":
		var n float64
		switch x := raw.(type) {
		case float64:
			n = x
		case int:
			n = float64(x)
		case string:
			s := strings.TrimSpace(x)
			if s == "" {
				if f.Required {
					return nil, fmt.Errorf("field %q is required", f.Key)
				}
				return f.Default, nil
			}
			parsed, err := strconv.ParseFloat(s, 64)
			if err != nil {
				return nil, fmt.Errorf("field %q must be a number", f.Key)
			}
			n = parsed
		default:
			return nil, fmt.Errorf("field %q must be a number", f.Key)
		}
		if f.Min != nil && n < *f.Min {
			return nil, fmt.Errorf("field %q must be >= %v", f.Key, *f.Min)
		}
		if f.Max != nil && n > *f.Max {
			return nil, fmt.Errorf("field %q must be <= %v", f.Key, *f.Max)
		}
		return n, nil
	case "select":
		s, ok := raw.(string)
		if !ok {
			return nil, fmt.Errorf("field %q must be a string", f.Key)
		}
		s = strings.TrimSpace(s)
		if s == "" && !f.Required {
			return "", nil
		}
		for _, opt := range f.Options {
			if opt.Value == s {
				return s, nil
			}
		}
		return nil, fmt.Errorf("field %q has invalid option %q", f.Key, s)
	case "string_list":
		var out []string
		switch x := raw.(type) {
		case []any:
			for _, elem := range x {
				s, ok := elem.(string)
				if !ok {
					return nil, fmt.Errorf("field %q items must be strings", f.Key)
				}
				s = strings.TrimSpace(s)
				if strings.ContainsAny(s, "\x00\r\n") {
					return nil, fmt.Errorf("field %q contains forbidden control character", f.Key)
				}
				if s != "" && !slices.Contains(out, s) {
					out = append(out, s)
				}
			}
		case []string:
			for _, s := range x {
				s = strings.TrimSpace(s)
				if s != "" && !slices.Contains(out, s) {
					out = append(out, s)
				}
			}
		case nil:
			out = []string{}
		default:
			return nil, fmt.Errorf("field %q must be a list of strings", f.Key)
		}
		if f.Required && len(out) == 0 {
			return nil, fmt.Errorf("field %q requires at least one item", f.Key)
		}
		if out == nil {
			out = []string{}
		}
		return out, nil
	default: // "string"
		s, ok := raw.(string)
		if !ok {
			if raw == nil {
				s = ""
			} else {
				return nil, fmt.Errorf("field %q must be a string", f.Key)
			}
		}
		s = strings.TrimSpace(s)
		if strings.ContainsAny(s, "\x00\r\n") {
			return nil, fmt.Errorf("field %q must be single-line without NUL bytes", f.Key)
		}
		if f.Required && s == "" {
			return nil, fmt.Errorf("field %q is required", f.Key)
		}
		return s, nil
	}
}

func (m *LocalPluginManager) SaveConfig(ctx context.Context, id string, req LocalPluginConfigSaveRequest) (LocalPluginConfigResponse, *LocalPluginView, error) {
	it, err := m.findByID(id)
	if err != nil {
		return LocalPluginConfigResponse{}, nil, err
	}
	if it.readOnly {
		return LocalPluginConfigResponse{}, nil, &localPluginConflictError{fmt.Sprintf("plugin %q is a read-only projection of %s", it.id, it.legacySource)}
	}
	lk := m.lockFor(it.id)
	lk.Lock()
	defer lk.Unlock()

	cfgPath, err := m.resolveConfigPath(it)
	if err != nil {
		return LocalPluginConfigResponse{}, nil, err
	}

	schemaByKey := map[string]LocalPluginField{}
	for _, f := range it.manifest.ConfigSchema {
		schemaByKey[f.Key] = f
	}

	configUpdates := map[string]any{}
	agentEnvUpdates := map[string]string{}
	secretUpdates := map[string]string{}
	var secretClears []string

	// Validate non-secret values against config_schema.
	for k, rawVal := range req.Values {
		f, ok := schemaByKey[k]
		if !ok {
			return LocalPluginConfigResponse{}, nil, &localPluginBadRequestError{fmt.Sprintf("unknown config field %q", k)}
		}
		if f.Type == "secret" {
			return LocalPluginConfigResponse{}, nil, &localPluginBadRequestError{fmt.Sprintf("secret field %q must be passed in secrets, not values", k)}
		}
		val, err := coerceSchemaValue(f, rawVal)
		if err != nil {
			return LocalPluginConfigResponse{}, nil, &localPluginBadRequestError{err.Error()}
		}
		if f.Target == "agent_env" {
			agentEnvUpdates[k] = fmt.Sprint(val)
		} else {
			configUpdates[k] = val
		}
	}

	// Validate required non-secret fields if not present in existing file either.
	existingCfg := m.readJSONMapFile(cfgPath)
	for _, f := range it.manifest.ConfigSchema {
		if f.Type == "secret" || !f.Required {
			continue
		}
		if _, sent := req.Values[f.Key]; sent {
			continue
		}
		if f.Target == "config" {
			if v, ok := existingCfg[f.Key]; !ok || v == nil || v == "" {
				return LocalPluginConfigResponse{}, nil, &localPluginBadRequestError{fmt.Sprintf("field %q is required", f.Key)}
			}
		}
	}

	// Validate secrets & clear_secrets (secrets ONLY touch SecretStore, never config.json/agent.json).
	for _, k := range req.ClearSecrets {
		f, ok := schemaByKey[k]
		if !ok || f.Type != "secret" {
			return LocalPluginConfigResponse{}, nil, &localPluginBadRequestError{fmt.Sprintf("invalid secret key %q in clear_secrets", k)}
		}
		secretClears = append(secretClears, k)
	}
	for k, v := range req.Secrets {
		f, ok := schemaByKey[k]
		if !ok || f.Type != "secret" {
			return LocalPluginConfigResponse{}, nil, &localPluginBadRequestError{fmt.Sprintf("invalid secret key %q", k)}
		}
		if strings.ContainsAny(v, "\x00\r\n") {
			return LocalPluginConfigResponse{}, nil, &localPluginBadRequestError{fmt.Sprintf("secret %q contains forbidden control character", k)}
		}
		if strings.TrimSpace(v) != "" {
			secretUpdates[k] = strings.TrimSpace(v)
		}
	}

	// 1) Persist secrets to 0600 secrets.json.
	ns := m.secretNamespace(it.id)
	if len(secretClears) > 0 && m.secrets != nil {
		if err := m.secrets.DeleteKeys(ns, secretClears...); err != nil {
			return LocalPluginConfigResponse{}, nil, fmt.Errorf("clear secrets: %w", err)
		}
	}
	if len(secretUpdates) > 0 && m.secrets != nil {
		if err := m.secrets.Update(ns, secretUpdates); err != nil {
			return LocalPluginConfigResponse{}, nil, fmt.Errorf("save secrets: %w", err)
		}
	}

	// 2) Atomically write non-secret config.json (0600), scrubbing any secret keys defensively.
	if len(configUpdates) > 0 {
		for k, v := range configUpdates {
			existingCfg[k] = v
		}
		for _, f := range it.manifest.ConfigSchema {
			if f.Type == "secret" {
				delete(existingCfg, f.Key)
			}
		}
		b, err := json.MarshalIndent(existingCfg, "", "  ")
		if err != nil {
			return LocalPluginConfigResponse{}, nil, err
		}
		b = append(b, '\n')
		if err := writeFileAtomic0600(cfgPath, b); err != nil {
			return LocalPluginConfigResponse{}, nil, fmt.Errorf("write config: %w", err)
		}
	}

	// 3) Atomically update non-secret agent.json env for target == "agent_env".
	if len(agentEnvUpdates) > 0 {
		if err := m.updatePluginAgentEnv(it, agentEnvUpdates); err != nil {
			return LocalPluginConfigResponse{}, nil, err
		}
	}

	// 4) Optional restart for running services.
	var updatedView *LocalPluginView
	if req.ApplyRestart && it.manifest.Kind == "service" {
		_, startCmd, stopCmd, restartCmd, _ := m.effectiveCommands(&it.manifest)
		if len(restartCmd) > 0 {
			_, _, _, _ = m.runPluginCmd(ctx, it, restartCmd, localPluginActionTimeout, nil)
		} else if len(stopCmd) > 0 && len(startCmd) > 0 {
			_, _, _, _ = m.runPluginCmd(ctx, it, stopCmd, localPluginActionTimeout, nil)
			_, _, _, _ = m.runPluginCmd(ctx, it, startCmd, localPluginActionTimeout, nil)
		}
	}
	if it.manifest.Kind == "provider" {
		m.syncProviderRegistration(it)
	}
	m.invalidateCache(it.id)
	probe := m.probeOne(ctx, it, true)
	v := m.buildView(it, probe)
	updatedView = &v
	m.refreshSummaryAsync(ctx)

	cfgResp, err := m.GetConfig(it.id)
	if err != nil {
		return LocalPluginConfigResponse{}, updatedView, err
	}
	return cfgResp, updatedView, nil
}

func (m *LocalPluginManager) updatePluginAgentEnv(it *discoveredLocalPlugin, updates map[string]string) error {
	if it.manifest.AgentFile == "" {
		return &localPluginBadRequestError{"agent_env target requires agent_file in plugin.json"}
	}
	agentPath, err := m.resolveSubSpecPath(it.manifest.AgentFile, it.resolvedDir)
	if err != nil {
		return &localPluginBadRequestError{err.Error()}
	}
	raw, err := os.ReadFile(agentPath)
	if err != nil {
		return fmt.Errorf("read agent_file: %w", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil || doc == nil {
		return fmt.Errorf("parse agent_file: %w", err)
	}
	envMap, _ := doc["env"].(map[string]any)
	if envMap == nil {
		envMap = map[string]any{}
	}
	for k, v := range updates {
		if !pluginEnvKeyRe.MatchString(k) {
			return &localPluginBadRequestError{fmt.Sprintf("invalid env key %q", k)}
		}
		if strings.TrimSpace(v) == "" {
			delete(envMap, k)
		} else {
			envMap[k] = v
		}
	}
	// Never keep secret fields inside agent.json.
	for _, f := range it.manifest.ConfigSchema {
		if f.Type == "secret" {
			delete(envMap, f.Key)
			if f.Env != "" {
				delete(envMap, f.Env)
			}
		}
	}
	doc["env"] = envMap
	b, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	return writeFileAtomic0600(agentPath, b)
}

// ---------------------------------------------------------------- Logs

func (m *LocalPluginManager) GetLogs(ctx context.Context, id string, reqLines int) (LocalPluginLogsResponse, error) {
	it, err := m.findByID(id)
	if err != nil {
		return LocalPluginLogsResponse{}, err
	}
	_, _, _, _, logsSpec := m.effectiveCommands(&it.manifest)
	if it.readOnly || logsSpec == nil {
		return LocalPluginLogsResponse{}, &localPluginBadRequestError{"plugin does not declare a logs source"}
	}
	lines := reqLines
	if lines <= 0 {
		lines = clampLogLines(logsSpec.TailLines)
	} else {
		lines = clampLogLines(lines)
	}

	cfgPath, err := m.resolveConfigPath(it)
	if err != nil {
		return LocalPluginLogsResponse{}, err
	}

	var rawBytes []byte
	var truncated bool
	var source string

	switch logsSpec.Type {
	case "file":
		logPath, err := m.resolveLogFilePath(logsSpec.Path, it, cfgPath)
		if err != nil {
			return LocalPluginLogsResponse{}, err
		}
		source = m.displayPath(logPath)
		data, trunc, rerr := readTailBytes(logPath, localPluginMaxLogBytes)
		if rerr != nil {
			if os.IsNotExist(rerr) {
				return LocalPluginLogsResponse{
					Lines:     []string{},
					Source:    source,
					Truncated: false,
					UpdatedAt: time.Now().UTC().Format(time.RFC3339),
				}, nil
			}
			return LocalPluginLogsResponse{}, fmt.Errorf("read log file: %w", rerr)
		}
		rawBytes = data
		truncated = trunc

	case "cmd":
		source = strings.Join(logsSpec.Cmd, " ")
		stdout, stderr, _, rerr := m.runPluginCmd(ctx, it, logsSpec.Cmd, localPluginLogsTimeout, map[string]string{
			"{{lines}}": strconv.Itoa(lines),
		})
		if rerr != nil && len(stdout) == 0 {
			errTxt := firstRedactedLine(m.secrets, stderr, 200)
			if errTxt == "" {
				errTxt = redactPluginText(m.secrets, rerr.Error())
			}
			return LocalPluginLogsResponse{}, errors.New(errTxt)
		}
		if len(stdout) > localPluginMaxLogBytes {
			rawBytes = stdout[len(stdout)-localPluginMaxLogBytes:]
			truncated = true
		} else {
			rawBytes = stdout
		}
	default:
		return LocalPluginLogsResponse{}, &localPluginBadRequestError{"unsupported logs type"}
	}

	redacted := redactPluginText(m.secrets, string(rawBytes))
	redacted = strings.ReplaceAll(redacted, "\r\n", "\n")
	allLines := strings.Split(strings.TrimRight(redacted, "\n"), "\n")
	if len(allLines) == 1 && allLines[0] == "" {
		allLines = []string{}
	}
	if len(allLines) > lines {
		allLines = allLines[len(allLines)-lines:]
		truncated = true
	}
	return LocalPluginLogsResponse{
		Lines:     allLines,
		Source:    source,
		Truncated: truncated,
		UpdatedAt: time.Now().UTC().Format(time.RFC3339),
	}, nil
}

func readTailBytes(path string, maxBytes int64) ([]byte, bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, false, err
	}
	if !fi.Mode().IsRegular() {
		return nil, false, errors.New("log path is not a regular file")
	}
	size := fi.Size()
	if size == 0 {
		return nil, false, nil
	}
	truncated := false
	start := int64(0)
	if size > maxBytes {
		start = size - maxBytes
		truncated = true
	}
	if _, err := f.Seek(start, io.SeekStart); err != nil {
		return nil, false, err
	}
	data, err := io.ReadAll(io.LimitReader(f, maxBytes))
	if err != nil {
		return nil, false, err
	}
	// If we started mid-line, drop the partial first line for readability.
	if truncated {
		if idx := bytes.IndexByte(data, '\n'); idx >= 0 && idx+1 < len(data) {
			data = data[idx+1:]
		}
	}
	return data, truncated, nil
}

// ---------------------------------------------------------------- Install preview & confirm (2-step)

func validateSourceURLOrPath(raw, home string) (sourceType string, normalized string, err error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", "", &localPluginBadRequestError{"source path or Git URL is required"}
	}
	if strings.ContainsAny(s, "\x00\r\n") {
		return "", "", &localPluginBadRequestError{"source contains forbidden control characters"}
	}
	if strings.HasPrefix(s, "-") {
		return "", "", &localPluginBadRequestError{"source cannot start with '-'"}
	}
	low := strings.ToLower(s)
	for _, bad := range []string{"http://", "file://", "ext::", "ftp://", "git://"} {
		if strings.HasPrefix(low, bad) {
			return "", "", &localPluginBadRequestError{fmt.Sprintf("unsupported or insecure source protocol (%s); only local paths, https://, ssh://, or git@ are allowed", bad)}
		}
	}
	if strings.HasPrefix(low, "https://") || strings.HasPrefix(low, "ssh://") {
		if strings.ContainsAny(s, " \t") {
			return "", "", &localPluginBadRequestError{"Git URL cannot contain whitespace"}
		}
		u, uerr := url.Parse(s)
		if uerr != nil || u.Host == "" {
			return "", "", &localPluginBadRequestError{"invalid Git URL"}
		}
		if strings.HasPrefix(low, "https://") {
			return "git_https", s, nil
		}
		return "git_ssh", s, nil
	}
	if localPluginGitAtRe.MatchString(s) {
		return "git_ssh", s, nil
	}
	if strings.Contains(s, "://") {
		return "", "", &localPluginBadRequestError{"unsupported URL scheme; only local paths, https://, ssh://, or git@ are allowed"}
	}
	// Local path: must be absolute or ~/...
	if s == "~" || strings.HasPrefix(s, "~/") {
		if home == "" {
			return "", "", &localPluginBadRequestError{"cannot expand '~': home directory unavailable"}
		}
		s = expandIn(home, s)
	} else if !filepath.IsAbs(s) {
		return "", "", &localPluginBadRequestError{"local plugin source must be an absolute path or start with ~/"}
	}
	clean := filepath.Clean(s)
	fi, serr := os.Stat(clean)
	if serr != nil {
		return "", "", &localPluginBadRequestError{"source path does not exist: " + serr.Error()}
	}
	if !fi.IsDir() {
		return "", "", &localPluginBadRequestError{"local plugin source must be a directory"}
	}
	return "local", clean, nil
}

func validateGitRef(ref string) error {
	if ref == "" {
		return nil
	}
	if strings.HasPrefix(ref, "-") || strings.Contains(ref, "..") || !localPluginRefRe.MatchString(ref) {
		return &localPluginBadRequestError{fmt.Sprintf("invalid git ref %q", ref)}
	}
	return nil
}

func inferPluginSourceType(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	low := strings.ToLower(s)
	switch {
	case strings.HasPrefix(low, "https://"):
		return "git_https"
	case strings.HasPrefix(low, "ssh://"), localPluginGitAtRe.MatchString(s):
		return "git_ssh"
	default:
		return "local"
	}
}

func sanitizePluginRepoURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || strings.ContainsAny(s, "\x00\r\n \t") {
		return ""
	}
	low := strings.ToLower(s)
	if strings.HasPrefix(low, "https://") || strings.HasPrefix(low, "ssh://") {
		u, err := url.Parse(s)
		if err != nil || u.Host == "" {
			return ""
		}
		if u.User != nil {
			if strings.HasPrefix(low, "https://") {
				u.User = nil
			} else if _, hasPass := u.User.Password(); hasPass {
				u.User = url.User(u.User.Username())
			}
		}
		return u.String()
	}
	if localPluginGitAtRe.MatchString(s) {
		return s
	}
	return ""
}

func (m *LocalPluginManager) displaySource(source, sourceType string) string {
	s := strings.TrimSpace(source)
	if s == "" {
		return ""
	}
	if sourceType == "" {
		sourceType = inferPluginSourceType(s)
	}
	if sourceType == "local" {
		return m.displayPath(s)
	}
	if clean := sanitizePluginRepoURL(s); clean != "" {
		return clean
	}
	return redactPluginText(m.secrets, s)
}

func resolvePluginUpdateSource(it *discoveredLocalPlugin) (source, ref, skipReason string, ok bool) {
	if it == nil {
		return "", "", "plugin not found", false
	}
	if it.readOnly {
		return "", "", fmt.Sprintf("read-only legacy projection (%s)", it.legacySource), false
	}
	src := strings.TrimSpace(it.meta.Source)
	if !it.meta.Managed || src == "" {
		if it.isSymlink {
			return "", "", "local symlink without recorded installation source (manage manually)", false
		}
		return "", "", "no installation source recorded (local/manual plugin; reinstall via `collie plugin add <source>` to track updates)", false
	}
	ref = strings.TrimSpace(it.meta.Ref)
	if ref == "HEAD" {
		ref = ""
	}
	return src, ref, "", true
}

func pluginHasUpdate(it *discoveredLocalPlugin, mf *LocalPluginPreviewManifest, latestCommit string, diff *LocalPluginUpdateDiff) bool {
	if it == nil || mf == nil {
		return false
	}
	if mf.Version != it.manifest.Version {
		return true
	}
	if latestCommit != "" && it.meta.Commit != "" && latestCommit != it.meta.Commit {
		return true
	}
	if mf.ManifestSHA256 != "" && it.meta.ManifestSHA256 != "" && mf.ManifestSHA256 != it.meta.ManifestSHA256 {
		return true
	}
	return diff != nil && diff.HasChanges
}

func (m *LocalPluginManager) pruneExpiredPreviewsLocked(now time.Time) {
	for tok, pv := range m.previews {
		if now.Sub(pv.createdAt) > localPluginPreviewTTL {
			if pv.tempDir != "" {
				_ = os.RemoveAll(pv.tempDir)
			}
			delete(m.previews, tok)
		}
	}
	for tok, bpv := range m.batchPreviews {
		if now.Sub(bpv.createdAt) > localPluginPreviewTTL {
			bpv.cleanupTempDirs()
			delete(m.batchPreviews, tok)
		}
	}
}

func (m *LocalPluginManager) collectPreviewCommands(mf *LocalPluginManifest) map[string][]string {
	status, start, stop, restart, logs := m.effectiveCommands(mf)
	cmds := map[string][]string{}
	if len(mf.InstallCmd) > 0 {
		cmds["install_cmd"] = slices.Clone(mf.InstallCmd)
	}
	if len(mf.UpdateCmd) > 0 {
		cmds["update_cmd"] = slices.Clone(mf.UpdateCmd)
	}
	if len(mf.UninstallCmd) > 0 {
		cmds["uninstall_cmd"] = slices.Clone(mf.UninstallCmd)
	}
	if len(status) > 0 {
		cmds["status_cmd"] = slices.Clone(status)
	}
	if len(start) > 0 {
		cmds["start_cmd"] = slices.Clone(start)
	}
	if len(stop) > 0 {
		cmds["stop_cmd"] = slices.Clone(stop)
	}
	if len(restart) > 0 {
		cmds["restart_cmd"] = slices.Clone(restart)
	}
	if logs != nil && logs.Type == "cmd" && len(logs.Cmd) > 0 {
		cmds["logs_cmd"] = slices.Clone(logs.Cmd)
	}
	if len(mf.DoctorCmd) > 0 {
		cmds["doctor_cmd"] = slices.Clone(mf.DoctorCmd)
	}
	return cmds
}

func fileSHA256Hex(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

func randomHexToken(nBytes int) (string, error) {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func (m *LocalPluginManager) stageSourceReadOnly(ctx context.Context, source, ref string) (stagedSourceResult, error) {
	sourceType, norm, err := validateSourceURLOrPath(source, m.home)
	if err != nil {
		return stagedSourceResult{}, err
	}
	ref = strings.TrimSpace(ref)
	if ref == "HEAD" {
		ref = ""
	}
	if err := validateGitRef(ref); err != nil {
		return stagedSourceResult{}, err
	}

	runGit := m.runGitFn
	if runGit == nil {
		runGit = pluginRunGitReadOnlyFn
	}

	if sourceType == "local" {
		res := stagedSourceResult{
			source:      norm,
			sourceType:  sourceType,
			resolvedDir: norm,
			commit:      "local directory",
		}
		if inside, gerr := runGit(ctx, norm, "rev-parse", "--is-inside-work-tree"); gerr == nil && strings.TrimSpace(inside) == "true" {
			if out, cerr := runGit(ctx, norm, "rev-parse", "--short", "HEAD"); cerr == nil && strings.TrimSpace(out) != "" {
				res.commit = strings.TrimSpace(out)
			}
			if out, cerr := runGit(ctx, norm, "rev-parse", "--abbrev-ref", "HEAD"); cerr == nil {
				if branch := strings.TrimSpace(out); branch != "" && branch != "HEAD" {
					res.resolvedRef = branch
				}
			}
			if out, cerr := runGit(ctx, norm, "remote", "get-url", "origin"); cerr == nil {
				res.repoURL = sanitizePluginRepoURL(out)
			}
		}
		return res, nil
	}

	// Git URL: shallow clone into isolated temp dir with strict protocol restrictions.
	tmp, err := os.MkdirTemp("", "collie-plugin-preview-*")
	if err != nil {
		return stagedSourceResult{}, err
	}
	cloneDir := filepath.Join(tmp, "repo")
	args := []string{"clone", "--depth=1", "--single-branch", "--no-recurse-submodules"}
	if ref != "" {
		args = append(args, "--branch", ref)
	}
	args = append(args, "--", norm, cloneDir)
	if _, err := runGit(ctx, tmp, args...); err != nil {
		_ = os.RemoveAll(tmp)
		return stagedSourceResult{}, fmt.Errorf("git clone failed: %s", redactPluginText(m.secrets, err.Error()))
	}
	commit, _ := runGit(ctx, cloneDir, "rev-parse", "--short", "HEAD")
	commit = strings.TrimSpace(commit)
	resolvedRef := ref
	if resolvedRef == "" {
		if b, berr := runGit(ctx, cloneDir, "rev-parse", "--abbrev-ref", "HEAD"); berr == nil {
			if branch := strings.TrimSpace(b); branch != "" && branch != "HEAD" {
				resolvedRef = branch
			}
		}
	}
	return stagedSourceResult{
		source:      norm,
		sourceType:  sourceType,
		repoURL:     sanitizePluginRepoURL(norm),
		resolvedDir: cloneDir,
		tempDir:     tmp,
		resolvedRef: resolvedRef,
		commit:      commit,
	}, nil
}

func runGitReadOnly(ctx context.Context, cwd string, args ...string) (string, error) {
	tctx, cancel := context.WithTimeout(ctx, localPluginInstallTimeout)
	defer cancel()
	cmd := exec.CommandContext(tctx, "git", args...)
	cmd.Dir = cwd
	configureCLIProcGroup(cmd)
	cmd.Env = mergePluginEnv(sanitizePluginBaseEnv(os.Environ()), map[string]string{
		"GIT_PROTOCOL_FROM_USER": "0",
		"GIT_ALLOW_PROTOCOL":     "https:ssh",
		"GIT_TERMINAL_PROMPT":    "0",
		"GIT_CONFIG_NOSYSTEM":    "1",
	})
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &limitedWriter{w: &outBuf, max: 64 * 1024}
	cmd.Stderr = &limitedWriter{w: &errBuf, max: 32 * 1024}
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errBuf.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", errors.New(msg)
	}
	return outBuf.String(), nil
}

func (m *LocalPluginManager) scanStagedManifests(rootDir string) ([]*stagedPreviewItem, error) {
	var manifestPaths []struct {
		rel  string
		full string
	}
	packFile := filepath.Join(rootDir, "collie-plugins.json")
	if raw, err := os.ReadFile(packFile); err == nil {
		if len(raw) > localPluginMaxManifestBytes {
			return nil, &localPluginBadRequestError{"collie-plugins.json is too large"}
		}
		var pack localPluginPackManifest
		if err := json.Unmarshal(raw, &pack); err != nil {
			return nil, &localPluginBadRequestError{"parse collie-plugins.json: " + err.Error()}
		}
		if len(pack.Plugins) == 0 {
			return nil, &localPluginBadRequestError{"collie-plugins.json lists no plugins"}
		}
		if len(pack.Plugins) > localPluginMaxPackCount {
			return nil, &localPluginBadRequestError{fmt.Sprintf("too many plugins in pack (max %d)", localPluginMaxPackCount)}
		}
		for _, rel := range pack.Plugins {
			rel = strings.TrimSpace(rel)
			if rel == "" || filepath.IsAbs(rel) || hasPathTraversalSegment(rel) {
				return nil, &localPluginBadRequestError{fmt.Sprintf("invalid plugin path %q in collie-plugins.json", rel)}
			}
			full := filepath.Clean(filepath.Join(rootDir, rel))
			if !isWithinDir(full, rootDir) {
				return nil, &localPluginBadRequestError{fmt.Sprintf("plugin path %q escapes repository root", rel)}
			}
			manifestPaths = append(manifestPaths, struct{ rel, full string }{rel: rel, full: full})
		}
	} else {
		single := filepath.Join(rootDir, "plugin.json")
		if _, serr := os.Stat(single); serr != nil {
			return nil, &localPluginBadRequestError{"source directory contains neither plugin.json nor collie-plugins.json"}
		}
		manifestPaths = append(manifestPaths, struct{ rel, full string }{rel: "plugin.json", full: single})
	}

	var items []*stagedPreviewItem
	seen := map[string]bool{}
	for _, entry := range manifestPaths {
		mf, _, err := loadLocalPluginManifestFile(entry.full, "")
		if err != nil {
			return nil, &localPluginBadRequestError{fmt.Sprintf("%s: %v", entry.rel, err)}
		}
		if seen[mf.ID] {
			return nil, &localPluginBadRequestError{fmt.Sprintf("duplicate plugin id %q in source", mf.ID)}
		}
		seen[mf.ID] = true
		hash, err := fileSHA256Hex(entry.full)
		if err != nil {
			return nil, err
		}
		subpath := filepath.Dir(entry.rel)
		if subpath == "." {
			subpath = ""
		}
		items = append(items, &stagedPreviewItem{
			id:             mf.ID,
			srcDir:         filepath.Dir(entry.full),
			subpath:        subpath,
			manifestPath:   entry.full,
			manifestSHA256: hash,
			manifest:       mf,
		})
	}
	return items, nil
}

func (m *LocalPluginManager) loadStagedSubpathManifest(rootDir, subpath, expectedID string) (*stagedPreviewItem, error) {
	sub := strings.TrimSpace(subpath)
	if sub == "" || filepath.IsAbs(sub) || hasPathTraversalSegment(sub) {
		return nil, &localPluginBadRequestError{fmt.Sprintf("invalid plugin subpath %q", subpath)}
	}
	full := filepath.Clean(filepath.Join(rootDir, sub, "plugin.json"))
	if !isWithinDir(full, rootDir) {
		return nil, &localPluginBadRequestError{fmt.Sprintf("plugin subpath %q escapes repository root", subpath)}
	}
	mf, _, err := loadLocalPluginManifestFile(full, expectedID)
	if err != nil {
		return nil, err
	}
	hash, err := fileSHA256Hex(full)
	if err != nil {
		return nil, err
	}
	return &stagedPreviewItem{
		id:             mf.ID,
		srcDir:         filepath.Dir(full),
		subpath:        filepath.ToSlash(filepath.Clean(sub)),
		manifestPath:   full,
		manifestSHA256: hash,
		manifest:       mf,
	}, nil
}

func (m *LocalPluginManager) buildPreviewManifest(st *stagedPreviewItem, existing *discoveredLocalPlugin) LocalPluginPreviewManifest {
	already := existing != nil
	exVer := ""
	var diff *LocalPluginUpdateDiff
	if already {
		exVer = existing.manifest.Version
		diff = m.computePluginManifestDiff(&existing.manifest, &st.manifest)
	}
	compat := evaluatePluginCompat(&st.manifest, m.home, true)
	return LocalPluginPreviewManifest{
		SchemaVersion:    st.manifest.SchemaVersion,
		ID:               st.id,
		Name:             st.manifest.Name,
		Subtitle:         st.manifest.Subtitle,
		Description:      st.manifest.Description,
		Kind:             st.manifest.Kind,
		Version:          st.manifest.Version,
		MinCollieVersion: st.manifest.MinCollieVersion,
		Icon:             orStr(st.manifest.Icon, defaultIconForKind(st.manifest.Kind)),
		Author:           st.manifest.Author,
		License:          st.manifest.License,
		Repository:       st.manifest.Repository,
		WebURL:           st.manifest.WebURL,
		Requires:         st.manifest.Requires,
		Permissions:      st.manifest.Permissions,
		Compat:           &compat,
		Diff:             diff,
		TargetDir:        m.displayPath(filepath.Join(m.pluginsRoot(), st.id)),
		AlreadyInstalled: already,
		ExistingVersion:  exVer,
		ManifestSHA256:   st.manifestSHA256,
		Commands:         m.collectPreviewCommands(&st.manifest),
		ConfigSchema:     st.manifest.ConfigSchema,
	}
}

// PreviewInstall performs Step 1 read-only inspection without executing any scripts.
func (m *LocalPluginManager) PreviewInstall(ctx context.Context, source, ref string) (LocalPluginPreviewResponse, error) {
	return m.createPreview(ctx, source, ref, "", "")
}

func (m *LocalPluginManager) createPreview(ctx context.Context, source, ref, forPlugin, subpathHint string) (LocalPluginPreviewResponse, error) {
	stagedSrc, err := m.stageSourceReadOnly(ctx, source, ref)
	if err != nil {
		return LocalPluginPreviewResponse{}, err
	}
	staged, scanErr := m.scanStagedManifests(stagedSrc.resolvedDir)
	if scanErr != nil {
		if forPlugin != "" && strings.TrimSpace(subpathHint) != "" {
			if subItem, subErr := m.loadStagedSubpathManifest(stagedSrc.resolvedDir, subpathHint, forPlugin); subErr == nil {
				staged = []*stagedPreviewItem{subItem}
				scanErr = nil
			}
		}
		if scanErr != nil {
			if stagedSrc.tempDir != "" {
				_ = os.RemoveAll(stagedSrc.tempDir)
			}
			return LocalPluginPreviewResponse{}, scanErr
		}
	} else if forPlugin != "" && strings.TrimSpace(subpathHint) != "" {
		foundTarget := false
		for _, st := range staged {
			if st.id == forPlugin {
				foundTarget = true
				break
			}
		}
		if !foundTarget {
			if subItem, subErr := m.loadStagedSubpathManifest(stagedSrc.resolvedDir, subpathHint, forPlugin); subErr == nil {
				staged = append(staged, subItem)
			}
		}
	}

	// Build existing plugin lookup for UI/CLI "will upgrade" hints & security diffing.
	existingByID := map[string]*discoveredLocalPlugin{}
	existingItems, _ := m.discover()
	for _, ex := range existingItems {
		if !ex.readOnly {
			existingByID[ex.id] = ex
		}
	}

	tok, err := randomHexToken(24)
	if err != nil {
		if stagedSrc.tempDir != "" {
			_ = os.RemoveAll(stagedSrc.tempDir)
		}
		return LocalPluginPreviewResponse{}, err
	}

	pv := &pendingPluginPreview{
		token:      tok,
		source:     stagedSrc.source,
		sourceType: stagedSrc.sourceType,
		repoURL:    stagedSrc.repoURL,
		ref:        stagedSrc.resolvedRef,
		commit:     stagedSrc.commit,
		tempDir:    stagedSrc.tempDir,
		createdAt:  time.Now(),
		forPlugin:  forPlugin,
		items:      map[string]*stagedPreviewItem{},
	}

	respPlugins := make([]LocalPluginPreviewManifest, 0, len(staged))
	for _, st := range staged {
		if forPlugin != "" && st.id != forPlugin {
			continue
		}
		pv.items[st.id] = st
		respPlugins = append(respPlugins, m.buildPreviewManifest(st, existingByID[st.id]))
	}
	if len(respPlugins) == 0 {
		if stagedSrc.tempDir != "" {
			_ = os.RemoveAll(stagedSrc.tempDir)
		}
		return LocalPluginPreviewResponse{}, &localPluginNotFoundError{fmt.Sprintf("plugin %q not found in source", forPlugin)}
	}

	m.mu.Lock()
	m.pruneExpiredPreviewsLocked(time.Now())
	m.previews[tok] = pv
	m.mu.Unlock()

	return LocalPluginPreviewResponse{
		PreviewToken: tok,
		SourceType:   stagedSrc.sourceType,
		ResolvedRef:  stagedSrc.resolvedRef,
		Commit:       stagedSrc.commit,
		Plugins:      respPlugins,
	}, nil
}

func (m *LocalPluginManager) takePreview(token string) (*pendingPluginPreview, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, &localPluginBadRequestError{"preview_token is required"}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pruneExpiredPreviewsLocked(time.Now())
	pv, ok := m.previews[token]
	if !ok {
		return nil, &localPluginBadRequestError{"preview_token is invalid or expired; please preview again"}
	}
	delete(m.previews, token)
	return pv, nil
}

func (m *LocalPluginManager) takeBatchPreview(token string) (*pendingBatchUpdatePreview, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, &localPluginBadRequestError{"preview_token is required"}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pruneExpiredPreviewsLocked(time.Now())
	bpv, ok := m.batchPreviews[token]
	if !ok {
		return nil, &localPluginBadRequestError{"preview_token is invalid or expired; please preview again"}
	}
	delete(m.batchPreviews, token)
	return bpv, nil
}

func copyPluginDirSafely(srcRoot, dstRoot string) error {
	srcEval, err := filepath.EvalSymlinks(srcRoot)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dstRoot, 0o700); err != nil {
		return err
	}
	return filepath.WalkDir(srcEval, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(srcEval, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		base := filepath.Base(path)
		if base == ".git" || base == ".meta.json" {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		dst := filepath.Join(dstRoot, rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			// Disallow symlinks that escape the staged plugin directory.
			resolved, err := filepath.EvalSymlinks(path)
			if err != nil || !isWithinDir(resolved, srcEval) {
				return fmt.Errorf("refusing symlink %q escaping plugin root", rel)
			}
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			return os.Symlink(target, dst)
		}
		if d.IsDir() {
			return os.MkdirAll(dst, 0o755)
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		perm := info.Mode().Perm() &^ 0o022 // strip group/world write bits for safety
		if perm&0o400 == 0 {
			perm |= 0o600
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(out, in)
		closeErr := out.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
		return os.Chmod(dst, perm)
	})
}

func (m *LocalPluginManager) installStagedItem(ctx context.Context, pv *pendingPluginPreview, st *stagedPreviewItem, isUpdate, allowRestart bool) (LocalPluginView, string, bool, error) {
	// Re-verify manifest digest matches preview to prevent TOCTOU tampering.
	curHash, err := fileSHA256Hex(st.manifestPath)
	if err != nil {
		return LocalPluginView{}, "", false, fmt.Errorf("read staged manifest: %w", err)
	}
	if curHash != st.manifestSHA256 {
		return LocalPluginView{}, "", false, &localPluginConflictError{"manifest changed since preview; please re-run preview"}
	}

	lk := m.lockFor(st.id)
	lk.Lock()
	defer lk.Unlock()

	if err := os.MkdirAll(m.pluginsRoot(), 0o700); err != nil {
		return LocalPluginView{}, "", false, err
	}
	targetDir := filepath.Join(m.pluginsRoot(), st.id)

	// Preserve existing config.json (or restore from uninstall backup if absent).
	var preservedConfig []byte
	existingCfgPath := filepath.Join(targetDir, "config.json")
	if b, err := os.ReadFile(existingCfgPath); err == nil {
		preservedConfig = b
	} else {
		backupPath := filepath.Join(m.configBackupsRoot(), st.id+".config.json")
		if b, err := os.ReadFile(backupPath); err == nil {
			preservedConfig = b
		}
	}

	// Preserve existing installed_at & disabled flags if upgrading.
	oldMeta := readLocalPluginMeta(targetDir)

	// Inspect currently running state before swap so running plugins can be smoothly restarted.
	var existingBefore *discoveredLocalPlugin
	if isUpdate && allowRestart && !oldMeta.Disabled {
		if lfi, lerr := os.Lstat(targetDir); lerr == nil && lfi.Mode()&os.ModeSymlink == 0 && lfi.IsDir() {
			mfPath := filepath.Join(targetDir, "plugin.json")
			if exMF, permErr, mfErr := loadLocalPluginManifestFile(mfPath, st.id); mfErr == nil && permErr == "" {
				existingBefore = &discoveredLocalPlugin{
					id:           st.id,
					dir:          targetDir,
					resolvedDir:  targetDir,
					manifestPath: mfPath,
					manifest:     exMF,
					meta:         oldMeta,
				}
			}
		}
	}
	var wasRunning bool
	var stoppedBeforeSwap bool
	var oldStartCmd []string
	if existingBefore != nil {
		oldStatusCmd, oStart, oldStopCmd, _, _ := m.effectiveCommands(&existingBefore.manifest)
		oldStartCmd = oStart
		_, newStartCmd, newStopCmd, newRestartCmd, _ := m.effectiveCommands(&st.manifest)
		canRestart := len(newRestartCmd) > 0 || (len(newStopCmd) > 0 && len(newStartCmd) > 0) || (len(oldStopCmd) > 0 && len(newStartCmd) > 0)
		if len(oldStatusCmd) > 0 && canRestart {
			preProbe := m.runProbe(ctx, existingBefore)
			if preProbe.state == "connected" {
				wasRunning = true
				// When the new manifest relies on stop+start (no restart_cmd), stop the
				// running instance before swapping targetDir so PID/state files inside
				// PLUGIN_DIR remain visible to stop_cmd.
				if len(newRestartCmd) == 0 && len(oldStopCmd) > 0 && len(newStartCmd) > 0 {
					_, stderr, _, serr := m.runPluginCmd(ctx, existingBefore, oldStopCmd, localPluginActionTimeout, nil)
					if serr != nil {
						errTxt := firstRedactedLine(m.secrets, stderr, 200)
						if errTxt == "" {
							errTxt = redactPluginText(m.secrets, serr.Error())
						}
						return LocalPluginView{}, "", false, fmt.Errorf("stop running plugin before update failed: %s", errTxt)
					}
					stoppedBeforeSwap = true
				}
			}
		}
	}

	// Stage copy into sibling temp dir then atomically swap in.
	stageDir, err := os.MkdirTemp(m.pluginsRoot(), ".stage-"+st.id+"-*")
	if err != nil {
		if stoppedBeforeSwap && len(oldStartCmd) > 0 && existingBefore != nil {
			_, _, _, _ = m.runPluginCmd(ctx, existingBefore, oldStartCmd, localPluginActionTimeout, nil)
		}
		return LocalPluginView{}, "", false, err
	}
	cleanupStage := true
	defer func() {
		if cleanupStage {
			_ = os.RemoveAll(stageDir)
		}
	}()
	if err := copyPluginDirSafely(st.srcDir, stageDir); err != nil {
		if stoppedBeforeSwap && len(oldStartCmd) > 0 && existingBefore != nil {
			_, _, _, _ = m.runPluginCmd(ctx, existingBefore, oldStartCmd, localPluginActionTimeout, nil)
		}
		return LocalPluginView{}, "", false, fmt.Errorf("stage plugin files: %w", err)
	}
	if preservedConfig != nil {
		if err := writeFileAtomic0600(filepath.Join(stageDir, "config.json"), preservedConfig); err != nil {
			if stoppedBeforeSwap && len(oldStartCmd) > 0 && existingBefore != nil {
				_, _, _, _ = m.runPluginCmd(ctx, existingBefore, oldStartCmd, localPluginActionTimeout, nil)
			}
			return LocalPluginView{}, "", false, fmt.Errorf("preserve config.json: %w", err)
		}
	}

	nowStr := time.Now().UTC().Format(time.RFC3339)
	installedAt := oldMeta.InstalledAt
	if installedAt == "" {
		installedAt = nowStr
	}
	repoURL := pv.repoURL
	if repoURL == "" {
		repoURL = sanitizePluginRepoURL(pv.source)
	}
	newMeta := LocalPluginMeta{
		Managed:        true,
		Source:         pv.source,
		SourceType:     pv.sourceType,
		RepoURL:        repoURL,
		Ref:            pv.ref,
		Commit:         pv.commit,
		Subpath:        st.subpath,
		ManifestSHA256: st.manifestSHA256,
		InstalledAt:    installedAt,
		UpdatedAt:      nowStr,
		Disabled:       oldMeta.Disabled,
	}
	if err := writeLocalPluginMeta(stageDir, newMeta); err != nil {
		if stoppedBeforeSwap && len(oldStartCmd) > 0 && existingBefore != nil {
			_, _, _, _ = m.runPluginCmd(ctx, existingBefore, oldStartCmd, localPluginActionTimeout, nil)
		}
		return LocalPluginView{}, "", false, fmt.Errorf("write .meta.json: %w", err)
	}

	// Atomic swap (with backup rollback if final rename fails).
	var oldSwap string
	if lfi, err := os.Lstat(targetDir); err == nil {
		if lfi.Mode()&os.ModeSymlink != 0 {
			if err := os.Remove(targetDir); err != nil {
				return LocalPluginView{}, "", false, err
			}
		} else {
			oldSwap = filepath.Join(m.pluginsRoot(), fmt.Sprintf(".old-%s-%d", st.id, time.Now().UnixNano()))
			if err := os.Rename(targetDir, oldSwap); err != nil {
				if stoppedBeforeSwap && len(oldStartCmd) > 0 && existingBefore != nil {
					_, _, _, _ = m.runPluginCmd(ctx, existingBefore, oldStartCmd, localPluginActionTimeout, nil)
				}
				return LocalPluginView{}, "", false, err
			}
		}
	}
	if err := os.Rename(stageDir, targetDir); err != nil {
		if oldSwap != "" {
			_ = os.Rename(oldSwap, targetDir)
			if stoppedBeforeSwap && len(oldStartCmd) > 0 && existingBefore != nil {
				_, _, _, _ = m.runPluginCmd(ctx, existingBefore, oldStartCmd, localPluginActionTimeout, nil)
			}
		}
		return LocalPluginView{}, "", false, err
	}
	cleanupStage = false
	if oldSwap != "" {
		_ = os.RemoveAll(oldSwap)
	}

	// Run optional install_cmd / update_cmd lifecycle hook after landing files.
	it, err := m.findByID(st.id)
	if err != nil {
		return LocalPluginView{}, "", false, err
	}
	var outLines []string
	hookCmd := it.manifest.InstallCmd
	if isUpdate && len(it.manifest.UpdateCmd) > 0 {
		hookCmd = it.manifest.UpdateCmd
	}
	if len(hookCmd) > 0 {
		stdout, stderr, _, rerr := m.runPluginCmd(ctx, it, hookCmd, localPluginInstallTimeout, nil)
		if s := firstRedactedLine(m.secrets, stdout, 200); s != "" {
			outLines = append(outLines, s)
		}
		if rerr != nil {
			errTxt := firstRedactedLine(m.secrets, stderr, 200)
			if errTxt == "" {
				errTxt = redactPluginText(m.secrets, rerr.Error())
			}
			return LocalPluginView{}, redactPluginText(m.secrets, strings.Join(outLines, "\n")), false, fmt.Errorf("lifecycle hook failed: %s", errTxt)
		}
	}

	// Smoothly restart plugins that were running prior to the update.
	restarted := false
	if isUpdate && allowRestart && wasRunning && !it.meta.Disabled {
		_, newStartCmd, newStopCmd, newRestartCmd, _ := m.effectiveCommands(&it.manifest)
		runRestartStep := func(argv []string) error {
			stdout, stderr, _, rerr := m.runPluginCmd(ctx, it, argv, localPluginActionTimeout, nil)
			if s := firstRedactedLine(m.secrets, stdout, 200); s != "" {
				outLines = append(outLines, s)
			}
			if rerr != nil {
				errTxt := firstRedactedLine(m.secrets, stderr, 200)
				if errTxt == "" {
					errTxt = redactPluginText(m.secrets, rerr.Error())
				}
				return errors.New(errTxt)
			}
			return nil
		}
		var restartErr error
		didRestart := false
		switch {
		case stoppedBeforeSwap && len(newStartCmd) > 0:
			didRestart = true
			restartErr = runRestartStep(newStartCmd)
		case len(newRestartCmd) > 0:
			didRestart = true
			restartErr = runRestartStep(newRestartCmd)
		case len(newStopCmd) > 0 && len(newStartCmd) > 0:
			didRestart = true
			if err := runRestartStep(newStopCmd); err != nil {
				restartErr = err
			} else {
				restartErr = runRestartStep(newStartCmd)
			}
		}
		if restartErr != nil {
			m.syncProviderRegistration(it)
			m.invalidateCache(it.id)
			probe := m.probeOne(ctx, it, true)
			view := m.buildView(it, probe)
			m.refreshSummaryAsync(ctx)
			return view, redactPluginText(m.secrets, strings.Join(outLines, "\n")), false, fmt.Errorf("updated to v%s, but restart failed: %s", it.manifest.Version, restartErr.Error())
		}
		restarted = didRestart
	}

	m.syncProviderRegistration(it)
	m.invalidateCache(it.id)
	probe := m.probeOne(ctx, it, true)
	view := m.buildView(it, probe)
	m.refreshSummaryAsync(ctx)
	return view, redactPluginText(m.secrets, strings.Join(outLines, "\n")), restarted, nil
}

// ConfirmInstall executes Step 2 after explicit human review and confirmation.
func (m *LocalPluginManager) ConfirmInstall(ctx context.Context, req LocalPluginInstallRequest) ([]LocalPluginView, string, error) {
	pv, err := m.takePreview(req.PreviewToken)
	if err != nil {
		return nil, "", err
	}
	if pv.tempDir != "" {
		defer os.RemoveAll(pv.tempDir)
	}
	if pv.forPlugin != "" {
		return nil, "", &localPluginBadRequestError{"preview_token belongs to an update flow, not install"}
	}

	selected := req.SelectedIDs
	if len(selected) == 0 {
		for id := range pv.items {
			selected = append(selected, id)
		}
		sort.Strings(selected)
	}

	var installed []LocalPluginView
	var outputs []string
	for _, rawID := range selected {
		id := strings.ToLower(strings.TrimSpace(rawID))
		st := pv.items[id]
		if st == nil {
			return installed, strings.Join(outputs, "\n"), &localPluginBadRequestError{fmt.Sprintf("selected plugin %q was not part of this preview", rawID)}
		}
		v, out, _, err := m.installStagedItem(ctx, pv, st, false, false)
		if err != nil {
			return installed, strings.Join(outputs, "\n"), err
		}
		installed = append(installed, v)
		if out != "" {
			outputs = append(outputs, out)
		}
	}
	return installed, strings.Join(outputs, "\n"), nil
}

// ---------------------------------------------------------------- Update

func (m *LocalPluginManager) Update(ctx context.Context, id string, req LocalPluginUpdateRequest) (LocalPluginUpdateResponse, error) {
	it, err := m.findByID(id)
	if err != nil {
		return LocalPluginUpdateResponse{}, err
	}
	if it.readOnly {
		return LocalPluginUpdateResponse{}, &localPluginConflictError{fmt.Sprintf("plugin %q is read-only (%s)", it.id, it.legacySource)}
	}

	// Step 1: dry_run check & diff preview.
	if req.DryRun || strings.TrimSpace(req.PreviewToken) == "" {
		var src, ref string
		if reqSource := strings.TrimSpace(req.Source); reqSource != "" {
			src = reqSource
			ref = strings.TrimSpace(req.Ref)
		} else {
			var ok bool
			var skipReason string
			src, ref, skipReason, ok = resolvePluginUpdateSource(it)
			if !ok {
				return LocalPluginUpdateResponse{}, &localPluginBadRequestError{skipReason}
			}
			if reqRef := strings.TrimSpace(req.Ref); reqRef != "" {
				ref = reqRef
			}
		}

		pvResp, err := m.createPreview(ctx, src, ref, it.id, it.meta.Subpath)
		if err != nil {
			return LocalPluginUpdateResponse{}, err
		}
		mf := pvResp.Plugins[0]
		diff := mf.Diff
		hasUpdate := pluginHasUpdate(it, &mf, pvResp.Commit, diff)
		if reqSource := strings.TrimSpace(req.Source); reqSource != "" {
			if _, normSrc, verr := validateSourceURLOrPath(reqSource, m.home); verr == nil {
				if !it.meta.Managed || strings.TrimSpace(it.meta.Source) != normSrc {
					hasUpdate = true
				}
			}
		}
		if reqRef := strings.TrimSpace(req.Ref); reqRef != "" && pvResp.ResolvedRef != it.meta.Ref {
			hasUpdate = true
		}
		return LocalPluginUpdateResponse{
			HasUpdate:      hasUpdate,
			CurrentVersion: it.manifest.Version,
			LatestVersion:  mf.Version,
			CurrentCommit:  it.meta.Commit,
			LatestCommit:   pvResp.Commit,
			Source:         m.displaySource(src, pvResp.SourceType),
			SourceType:     pvResp.SourceType,
			Ref:            pvResp.ResolvedRef,
			PreviewToken:   pvResp.PreviewToken,
			Manifest:       &mf,
			Diff:           diff,
		}, nil
	}

	// Step 2: apply confirmed update.
	prevVersion := it.manifest.Version
	prevCommit := it.meta.Commit
	pv, err := m.takePreview(req.PreviewToken)
	if err != nil {
		return LocalPluginUpdateResponse{}, err
	}
	if pv.tempDir != "" {
		defer os.RemoveAll(pv.tempDir)
	}
	if pv.forPlugin != it.id {
		return LocalPluginUpdateResponse{}, &localPluginBadRequestError{"preview_token does not match target plugin"}
	}
	st := pv.items[it.id]
	if st == nil {
		return LocalPluginUpdateResponse{}, &localPluginNotFoundError{"staged plugin missing from preview"}
	}
	view, out, restarted, err := m.installStagedItem(ctx, pv, st, true, !req.NoRestart)
	if err != nil {
		return LocalPluginUpdateResponse{}, err
	}
	return LocalPluginUpdateResponse{
		HasUpdate:       false,
		PreviousVersion: prevVersion,
		CurrentVersion:  view.Version,
		LatestVersion:   view.Version,
		PreviousCommit:  prevCommit,
		CurrentCommit:   pv.commit,
		LatestCommit:    pv.commit,
		Source:          m.displaySource(pv.source, pv.sourceType),
		SourceType:      pv.sourceType,
		Ref:             pv.ref,
		Restarted:       restarted,
		Plugin:          &view,
		Output:          out,
	}, nil
}

func summarizeBatchUpdateItems(items []LocalPluginBatchUpdateItem) LocalPluginBatchUpdateSummary {
	sum := LocalPluginBatchUpdateSummary{Total: len(items)}
	for _, it := range items {
		switch it.Status {
		case "update_available":
			sum.UpdateAvailable++
		case "updated":
			sum.Updated++
		case "up_to_date":
			sum.UpToDate++
		case "skipped":
			sum.Skipped++
		case "failed":
			sum.Failed++
		}
	}
	return sum
}

// UpdateAll checks or updates all installed plugins that have recorded sources.
// Plugins sharing the same canonical (source, ref) are staged once per batch,
// manual/untracked/read-only plugins are cleanly skipped without error, and
// per-plugin failures are isolated so healthy plugins still complete.
func (m *LocalPluginManager) UpdateAll(ctx context.Context, req LocalPluginBatchUpdateRequest) (LocalPluginBatchUpdateResponse, error) {
	// Step 1: dry_run check & diff preview across all installed plugins.
	if req.DryRun || strings.TrimSpace(req.PreviewToken) == "" {
		return m.previewUpdateAll(ctx)
	}
	// Step 2: apply confirmed batch update using one-time preview token.
	return m.applyUpdateAll(ctx, req)
}

func (m *LocalPluginManager) previewUpdateAll(ctx context.Context) (LocalPluginBatchUpdateResponse, error) {
	discovered, loadErrs := m.discover()
	if loadErrs == nil {
		loadErrs = []LocalPluginLoadError{}
	}
	if len(discovered) == 0 {
		return LocalPluginBatchUpdateResponse{
			DryRun:  true,
			Items:   []LocalPluginBatchUpdateItem{},
			Errors:  loadErrs,
			Summary: LocalPluginBatchUpdateSummary{},
		}, nil
	}

	type sourceGroup struct {
		key        string
		source     string
		sourceType string
		ref        string
		indices    []int
	}

	items := make([]LocalPluginBatchUpdateItem, len(discovered))
	groupsByKey := map[string]*sourceGroup{}
	var groupOrder []string

	for i, it := range discovered {
		base := LocalPluginBatchUpdateItem{
			ID:             it.id,
			Name:           it.manifest.Name,
			Kind:           it.manifest.Kind,
			CurrentVersion: it.manifest.Version,
			CurrentCommit:  it.meta.Commit,
			Subpath:        it.meta.Subpath,
		}
		if it.permError != "" {
			base.Status = "failed"
			base.Error = redactPluginText(m.secrets, it.permError)
			items[i] = base
			continue
		}
		src, ref, skipReason, ok := resolvePluginUpdateSource(it)
		if !ok {
			base.Status = "skipped"
			base.SkipReason = skipReason
			items[i] = base
			continue
		}
		srcType, normSrc, vErr := validateSourceURLOrPath(src, m.home)
		if vErr != nil {
			base.Status = "failed"
			base.Source = m.displaySource(src, inferPluginSourceType(src))
			base.SourceType = inferPluginSourceType(src)
			base.Ref = ref
			base.Error = redactPluginText(m.secrets, vErr.Error())
			items[i] = base
			continue
		}
		if err := validateGitRef(ref); err != nil {
			base.Status = "failed"
			base.Source = m.displaySource(normSrc, srcType)
			base.SourceType = srcType
			base.Ref = ref
			base.Error = redactPluginText(m.secrets, err.Error())
			items[i] = base
			continue
		}
		base.Source = m.displaySource(normSrc, srcType)
		base.SourceType = srcType
		base.Ref = ref
		items[i] = base

		key := srcType + "\x00" + normSrc + "\x00" + ref
		grp := groupsByKey[key]
		if grp == nil {
			grp = &sourceGroup{
				key:        key,
				source:     normSrc,
				sourceType: srcType,
				ref:        ref,
			}
			groupsByKey[key] = grp
			groupOrder = append(groupOrder, key)
		}
		grp.indices = append(grp.indices, i)
	}

	stagedSources := map[string]*stagedSourceResult{}
	sourceKeyByID := map[string]string{}
	stagedByID := map[string]*stagedPreviewItem{}
	usedSourceKeys := map[string]bool{}
	requiresConfirmation := false

	cleanupUnused := func() {
		for k, src := range stagedSources {
			if !usedSourceKeys[k] && src != nil && src.tempDir != "" {
				_ = os.RemoveAll(src.tempDir)
				src.tempDir = ""
				delete(stagedSources, k)
			}
		}
	}

	for _, key := range groupOrder {
		grp := groupsByKey[key]
		stagedSrc, err := m.stageSourceReadOnly(ctx, grp.source, grp.ref)
		if err != nil {
			msg := redactPluginText(m.secrets, err.Error())
			for _, idx := range grp.indices {
				items[idx].Status = "failed"
				items[idx].Error = msg
			}
			continue
		}
		srcCopy := stagedSrc
		stagedSources[key] = &srcCopy

		stagedList, scanErr := m.scanStagedManifests(stagedSrc.resolvedDir)
		byID := map[string]*stagedPreviewItem{}
		for _, st := range stagedList {
			byID[st.id] = st
		}

		for _, idx := range grp.indices {
			it := discovered[idx]
			items[idx].Source = m.displaySource(stagedSrc.source, stagedSrc.sourceType)
			items[idx].SourceType = stagedSrc.sourceType
			items[idx].Ref = stagedSrc.resolvedRef
			items[idx].LatestCommit = stagedSrc.commit

			st := byID[it.id]
			if st == nil && strings.TrimSpace(it.meta.Subpath) != "" {
				if subItem, subErr := m.loadStagedSubpathManifest(stagedSrc.resolvedDir, it.meta.Subpath, it.id); subErr == nil {
					st = subItem
				}
			}
			if st == nil {
				items[idx].Status = "failed"
				if scanErr != nil {
					items[idx].Error = redactPluginText(m.secrets, scanErr.Error())
				} else {
					items[idx].Error = fmt.Sprintf("plugin %q not found in source %s", it.id, items[idx].Source)
				}
				continue
			}

			mf := m.buildPreviewManifest(st, it)
			diff := mf.Diff
			hasUpd := pluginHasUpdate(it, &mf, stagedSrc.commit, diff)
			items[idx].LatestVersion = mf.Version
			items[idx].Subpath = st.subpath
			items[idx].HasUpdate = hasUpd
			items[idx].Manifest = &mf
			items[idx].Diff = diff
			if hasUpd {
				items[idx].Status = "update_available"
				sourceKeyByID[it.id] = key
				stagedByID[it.id] = st
				usedSourceKeys[key] = true
				if diff != nil && diff.RequiresConfirmation {
					requiresConfirmation = true
				}
			} else {
				items[idx].Status = "up_to_date"
			}
		}
	}

	cleanupUnused()

	summary := summarizeBatchUpdateItems(items)
	var previewToken string
	if summary.UpdateAvailable > 0 {
		tok, err := randomHexToken(24)
		if err != nil {
			for _, src := range stagedSources {
				if src != nil && src.tempDir != "" {
					_ = os.RemoveAll(src.tempDir)
				}
			}
			return LocalPluginBatchUpdateResponse{}, err
		}
		previewToken = tok
		bpv := &pendingBatchUpdatePreview{
			token:         tok,
			createdAt:     time.Now(),
			sources:       stagedSources,
			items:         slices.Clone(items),
			loadErrors:    slices.Clone(loadErrs),
			sourceKeyByID: sourceKeyByID,
			stagedByID:    stagedByID,
		}
		m.mu.Lock()
		m.pruneExpiredPreviewsLocked(time.Now())
		m.batchPreviews[tok] = bpv
		m.mu.Unlock()
	}

	return LocalPluginBatchUpdateResponse{
		DryRun:               true,
		PreviewToken:         previewToken,
		RequiresConfirmation: requiresConfirmation,
		Items:                items,
		Errors:               loadErrs,
		Summary:              summary,
	}, nil
}

func (m *LocalPluginManager) applyUpdateAll(ctx context.Context, req LocalPluginBatchUpdateRequest) (LocalPluginBatchUpdateResponse, error) {
	bpv, err := m.takeBatchPreview(req.PreviewToken)
	if err != nil {
		return LocalPluginBatchUpdateResponse{}, err
	}
	defer bpv.cleanupTempDirs()

	var selectedSet map[string]bool
	if len(req.SelectedIDs) > 0 {
		selectedSet = map[string]bool{}
		for _, rawID := range req.SelectedIDs {
			id := strings.ToLower(strings.TrimSpace(rawID))
			if id == "" {
				continue
			}
			if bpv.stagedByID[id] == nil {
				return LocalPluginBatchUpdateResponse{}, &localPluginBadRequestError{fmt.Sprintf("selected plugin %q is not pending update in this preview", rawID)}
			}
			selectedSet[id] = true
		}
	}

	results := make([]LocalPluginBatchUpdateItem, 0, len(bpv.items))
	for _, planned := range bpv.items {
		res := planned
		if planned.Status != "update_available" {
			results = append(results, res)
			continue
		}
		if selectedSet != nil && !selectedSet[planned.ID] {
			res.Status = "skipped"
			res.HasUpdate = false
			res.SkipReason = "not selected"
			results = append(results, res)
			continue
		}

		st := bpv.stagedByID[planned.ID]
		src := bpv.sources[bpv.sourceKeyByID[planned.ID]]
		if st == nil || src == nil {
			res.Status = "failed"
			res.Error = "staged plugin source missing from batch preview"
			results = append(results, res)
			continue
		}

		pv := &pendingPluginPreview{
			source:     src.source,
			sourceType: src.sourceType,
			repoURL:    src.repoURL,
			ref:        src.resolvedRef,
			commit:     src.commit,
			forPlugin:  planned.ID,
		}
		view, out, restarted, ierr := m.installStagedItem(ctx, pv, st, true, !req.NoRestart)
		if ierr != nil {
			res.Status = "failed"
			res.Error = redactPluginText(m.secrets, ierr.Error())
			res.Output = out
			if view.ID != "" {
				vCopy := view
				res.Plugin = &vCopy
			}
			results = append(results, res)
			continue
		}

		vCopy := view
		res.Status = "updated"
		res.HasUpdate = false
		res.LatestVersion = view.Version
		res.LatestCommit = src.commit
		res.Restarted = restarted
		res.Plugin = &vCopy
		res.Output = out
		results = append(results, res)
	}

	loadErrs := bpv.loadErrors
	if loadErrs == nil {
		loadErrs = []LocalPluginLoadError{}
	}
	return LocalPluginBatchUpdateResponse{
		DryRun:  false,
		Items:   results,
		Errors:  loadErrs,
		Summary: summarizeBatchUpdateItems(results),
	}, nil
}

// ---------------------------------------------------------------- Uninstall

func (m *LocalPluginManager) Uninstall(ctx context.Context, id string, keepConfig bool) error {
	it, err := m.findByID(id)
	if err != nil {
		return err
	}
	if it.readOnly {
		return &localPluginConflictError{fmt.Sprintf("只读投影项不可通过界面卸载，请手动管理文件：%s", it.legacySource)}
	}
	lk := m.lockFor(it.id)
	lk.Lock()
	defer lk.Unlock()

	// Verify target path is strictly a direct child of ~/.collie/plugins/.
	expectedDir := filepath.Join(m.pluginsRoot(), it.id)
	if filepath.Clean(it.dir) != filepath.Clean(expectedDir) {
		return &localPluginBadRequestError{"refusing to uninstall path outside ~/.collie/plugins/"}
	}

	// Best-effort stop running service first.
	_, _, stopCmd, _, _ := m.effectiveCommands(&it.manifest)
	if len(stopCmd) > 0 && it.permError == "" {
		_, _, _, _ = m.runPluginCmd(ctx, it, stopCmd, localPluginActionTimeout, nil)
	}

	// Run optional uninstall_cmd before removing files.
	if len(it.manifest.UninstallCmd) > 0 && it.permError == "" {
		_, stderr, _, rerr := m.runPluginCmd(ctx, it, it.manifest.UninstallCmd, localPluginInstallTimeout, nil)
		if rerr != nil {
			errTxt := firstRedactedLine(m.secrets, stderr, 200)
			if errTxt == "" {
				errTxt = redactPluginText(m.secrets, rerr.Error())
			}
			return fmt.Errorf("uninstall_cmd failed: %s", errTxt)
		}
	}

	cfgPath, cfgErr := m.resolveConfigPath(it)
	backupPath := filepath.Join(m.configBackupsRoot(), it.id+".config.json")
	if keepConfig {
		if cfgErr == nil && isWithinDir(cfgPath, it.resolvedDir) {
			if b, err := os.ReadFile(cfgPath); err == nil {
				_ = writeFileAtomic0600(backupPath, b)
			}
		}
	} else {
		_ = os.Remove(backupPath)
		if cfgErr == nil && (isWithinDir(cfgPath, it.resolvedDir) || isWithinDir(cfgPath, m.collieDir)) {
			_ = os.Remove(cfgPath)
		}
		if m.secrets != nil {
			_ = m.secrets.Delete(m.secretNamespace(it.id))
		}
	}

	// Remove symlink (unlink only, NEVER delete symlink target) or managed directory.
	lfi, err := os.Lstat(expectedDir)
	if err != nil {
		return err
	}
	if lfi.Mode()&os.ModeSymlink != 0 {
		if err := os.Remove(expectedDir); err != nil {
			return err
		}
	} else {
		if !it.meta.Managed {
			// Verify directory only sits under ~/.collie/plugins/<id> and remove safely.
			if !isWithinDir(expectedDir, m.pluginsRoot()) {
				return &localPluginBadRequestError{"refusing to delete unmanaged directory outside plugins root"}
			}
		}
		if err := os.RemoveAll(expectedDir); err != nil {
			return err
		}
	}

	if m.integrations != nil && it.manifest.Kind == "provider" {
		m.integrations.Unregister(it.id)
	}
	m.invalidateCache(it.id)
	m.refreshSummaryAsync(ctx)
	return nil
}

// ---------------------------------------------------------------- Zero-breaking provider & agent bridge integration

func (m *LocalPluginManager) loadProviderSpec(it *discoveredLocalPlugin) (*CLIProvider, error) {
	if it.manifest.Provider != nil {
		spec := *it.manifest.Provider
		if spec.Kind == "" {
			spec.Kind = it.id
		}
		if spec.Name == "" {
			spec.Name = it.manifest.Name
		}
		return buildCLIProviderFromSpec(spec, it.manifestPath)
	}
	if it.manifest.ProviderFile != "" {
		p, err := m.resolveSubSpecPath(it.manifest.ProviderFile, it.resolvedDir)
		if err != nil {
			return nil, err
		}
		return loadCLIProvider(p)
	}
	return nil, nil
}

func (m *LocalPluginManager) loadAgentSpec(it *discoveredLocalPlugin) (*AgentPluginSpec, error) {
	if it.manifest.Agent != nil {
		spec := *it.manifest.Agent
		if spec.ID == "" && spec.Kind == "" {
			spec.ID = it.id
		}
		if spec.Label == "" && spec.Name == "" {
			spec.Label = it.manifest.Name
		}
		if strings.TrimSpace(spec.QuotaKind) == "" && it.manifest.QuotaKind != "" {
			spec.QuotaKind = it.manifest.QuotaKind
		}
		if spec.ContextWindow == 0 && it.manifest.ContextWindow > 0 {
			spec.ContextWindow = it.manifest.ContextWindow
		}
		if spec.AutoCompactWindow == 0 && it.manifest.AutoCompactWindow > 0 {
			spec.AutoCompactWindow = it.manifest.AutoCompactWindow
		}
		if err := normalizeAndValidatePluginSpec(&spec); err != nil {
			return nil, err
		}
		spec.SourceFile = filepath.Join("plugins", it.id, "plugin.json")
		return &spec, nil
	}
	if it.manifest.AgentFile != "" {
		p, err := m.resolveSubSpecPath(it.manifest.AgentFile, it.resolvedDir)
		if err != nil {
			return nil, err
		}
		spec, err := loadAgentPluginFile(p)
		if err != nil {
			return nil, err
		}
		if spec.QuotaKind == "" && it.manifest.QuotaKind != "" {
			spec.QuotaKind = it.manifest.QuotaKind
		}
		if spec.ContextWindow == 0 && it.manifest.ContextWindow > 0 {
			spec.ContextWindow = it.manifest.ContextWindow
		}
		if spec.AutoCompactWindow == 0 && it.manifest.AutoCompactWindow > 0 {
			spec.AutoCompactWindow = it.manifest.AutoCompactWindow
		}
		if err := validateOptionalContextWindows(spec.ContextWindow, spec.AutoCompactWindow); err != nil {
			return nil, err
		}
		if rel, rerr := filepath.Rel(canonicalPluginPath(m.collieDir), canonicalPluginPath(p)); rerr == nil && rel != "" && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
			spec.SourceFile = filepath.ToSlash(rel)
		} else {
			spec.SourceFile = filepath.Join("plugins", it.id, filepath.Base(p))
		}
		return spec, nil
	}
	return nil, nil
}

func (m *LocalPluginManager) syncProviderRegistration(it *discoveredLocalPlugin) {
	if m.integrations == nil || it.manifest.Kind != "provider" {
		return
	}
	if it.meta.Disabled {
		m.integrations.Unregister(it.id)
		return
	}
	cp, err := m.loadProviderSpec(it)
	if err != nil || cp == nil {
		return
	}
	m.integrations.Register(newGitForgeAdapter(m.integrations.sp, m.integrations, cp))
	m.integrations.Reload(it.id)
}

// discoverPluginCLIProviders scans <collieDir>/plugins/<id>/plugin.json for
// kind=="provider" plugins so DiscoverCLIProviders stays 100% compatible with both layouts.
func discoverPluginCLIProviders(collieDir string) ([]*CLIProvider, map[string]bool) {
	if strings.TrimSpace(collieDir) == "" {
		return nil, nil
	}
	mgr := newLocalPluginManager(collieDir, inferHomeForCollieDir(collieDir), nil, nil, nil)
	root := mgr.pluginsRoot()
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, nil
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	var out []*CLIProvider
	disabled := map[string]bool{}
	for _, ent := range entries {
		name := ent.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		entryPath := filepath.Join(root, name)
		lfi, err := os.Lstat(entryPath)
		if err != nil {
			continue
		}
		resolved := entryPath
		if lfi.Mode()&os.ModeSymlink != 0 {
			r, err := filepath.EvalSymlinks(entryPath)
			if err != nil {
				continue
			}
			resolved = r
		}
		fi, err := os.Stat(resolved)
		if err != nil || !fi.IsDir() {
			continue
		}
		mf, permErr, err := loadLocalPluginManifestFile(filepath.Join(resolved, "plugin.json"), name)
		if err != nil || permErr != "" || mf.Kind != "provider" {
			continue
		}
		meta := readLocalPluginMeta(resolved)
		if meta.Disabled {
			disabled[mf.ID] = true
			continue
		}
		it := &discoveredLocalPlugin{
			id:           mf.ID,
			dir:          entryPath,
			resolvedDir:  resolved,
			manifestPath: filepath.Join(resolved, "plugin.json"),
			manifest:     mf,
			meta:         meta,
		}
		cp, err := mgr.loadProviderSpec(it)
		if err != nil {
			log.Printf("skip plugin provider %s: %v", name, err)
			continue
		}
		if cp != nil {
			out = append(out, cp)
		}
	}
	return out, disabled
}

// discoverPluginAgentSpecs scans <collieDir>/plugins/<id>/plugin.json for
// kind=="bridge" plugins so DiscoverAgentPlugins supports both agents/*.json and plugins/<id>/.
func discoverPluginAgentSpecs(collieDir string) ([]*AgentPluginSpec, map[string]bool, []AgentPluginError) {
	if strings.TrimSpace(collieDir) == "" {
		return nil, nil, nil
	}
	mgr := newLocalPluginManager(collieDir, inferHomeForCollieDir(collieDir), nil, nil, nil)
	root := mgr.pluginsRoot()
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, nil, nil
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	var out []*AgentPluginSpec
	disabled := map[string]bool{}
	var errs []AgentPluginError
	for _, ent := range entries {
		name := ent.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		entryPath := filepath.Join(root, name)
		lfi, err := os.Lstat(entryPath)
		if err != nil {
			continue
		}
		resolved := entryPath
		if lfi.Mode()&os.ModeSymlink != 0 {
			r, err := filepath.EvalSymlinks(entryPath)
			if err != nil {
				continue
			}
			resolved = r
		}
		fi, err := os.Stat(resolved)
		if err != nil || !fi.IsDir() {
			continue
		}
		mfPath := filepath.Join(resolved, "plugin.json")
		mf, permErr, err := loadLocalPluginManifestFile(mfPath, name)
		if err != nil || permErr != "" || mf.Kind != "bridge" {
			continue
		}
		meta := readLocalPluginMeta(resolved)
		if meta.Disabled {
			disabled[mf.ID] = true
			continue
		}
		it := &discoveredLocalPlugin{
			id:           mf.ID,
			dir:          entryPath,
			resolvedDir:  resolved,
			manifestPath: mfPath,
			manifest:     mf,
			meta:         meta,
		}
		spec, err := mgr.loadAgentSpec(it)
		if err != nil {
			errs = append(errs, AgentPluginError{File: filepath.Join("plugins", name, "plugin.json"), Error: err.Error()})
			continue
		}
		if spec != nil {
			out = append(out, spec)
		}
	}
	return out, disabled, errs
}

// pluginSecretEnvLookup returns secret env vars declared for a bridge plugin in secrets.json.
func pluginSecretEnvLookup(collieDir, pluginID string) map[string]string {
	if collieDir == "" || pluginID == "" {
		return nil
	}
	ss, err := openSecretStore(collieDir)
	if err != nil || ss == nil {
		return nil
	}
	mgr := newLocalPluginManager(collieDir, inferHomeForCollieDir(collieDir), ss, nil, nil)
	it, err := mgr.findByID(pluginID)
	if err != nil || it.readOnly {
		return nil
	}
	return mgr.secretEnvForPlugin(pluginID, it.manifest.ConfigSchema)
}

type pluginQuotaProbeResult struct {
	PluginID    string
	Kind        string
	Name        string
	HasQuota    bool
	Quota       AgentQuota
	ProbeFailed bool
	TimedOut    bool
	ErrNote     string
	Duration    time.Duration
}

func (m *LocalPluginManager) pluginQuotaIdentity(it *discoveredLocalPlugin) (agentKind, defaultQuotaKind, name string) {
	pluginID := strings.ToLower(strings.TrimSpace(it.id))
	name = strings.TrimSpace(it.manifest.Name)
	defaultQuotaKind = normalizeOptionalQuotaKind(it.manifest.QuotaKind)
	if it.manifest.Kind == "bridge" {
		if spec, err := m.loadAgentSpec(it); err == nil && spec != nil {
			if spec.ID != "" {
				agentKind = spec.ID
			}
			if spec.QuotaKind != "" {
				defaultQuotaKind = spec.QuotaKind
			}
			if strings.TrimSpace(spec.Label) != "" {
				name = strings.TrimSpace(spec.Label)
			}
		}
		if agentKind == "" {
			agentKind = pluginID
		}
	}
	if defaultQuotaKind == "" {
		defaultQuotaKind = firstNonEmpty(agentKind, pluginID)
	}
	if name == "" {
		name = defaultQuotaKind
	}
	return agentKind, defaultQuotaKind, name
}

func (m *LocalPluginManager) pluginDefaultQuotaIdentity(it *discoveredLocalPlugin) (kind, name string) {
	_, defQuotaKind, defName := m.pluginQuotaIdentity(it)
	return defQuotaKind, defName
}

func (m *LocalPluginManager) annotateProbeQuotaMeta(it *discoveredLocalPlugin, res *cachedPluginProbe) {
	if m == nil || it == nil || res == nil {
		return
	}
	agentKind, defQuotaKind, defName := m.pluginQuotaIdentity(it)
	res.agentKind = agentKind
	if res.quota == nil {
		return
	}
	if ag, ok := normalizePluginQuotaPayload(defQuotaKind, defName, res.quota, m.secrets, time.Now()); ok {
		res.quotaKind = ag.Kind
		var assoc []string
		if agentKind != "" {
			assoc = []string{agentKind}
		}
		res.quotaAgentKinds = mergeQuotaAgentKinds(ag.Kind, ag.AgentKinds, assoc)
	}
}

// CachedQuotaKindForAgent resolves the /api/quota kind last reported by an
// enabled plugin for agentKind from in-memory probeCache without running any
// subprocesses or touching disk.
func (m *LocalPluginManager) CachedQuotaKindForAgent(agentKind string) string {
	if m == nil {
		return ""
	}
	target := normalizeQuotaKind(agentKind)
	if target == "" {
		return ""
	}
	_, isBuiltin := kinds[target]

	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.probeCache) == 0 {
		return ""
	}
	ids := make([]string, 0, len(m.probeCache))
	for id := range m.probeCache {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	// Pass 1: direct match on the bridge agent itself (or non-builtin plugin ID).
	for _, id := range ids {
		c := m.probeCache[id]
		if (!c.enabled && c.state == "disabled") || c.quotaKind == "" {
			continue
		}
		if c.agentKind == target || (!isBuiltin && c.agentKind == "" && strings.ToLower(strings.TrimSpace(id)) == target) {
			return c.quotaKind
		}
	}
	// Pass 2: shared provider/gateway plugin declaring or associated with agent_kinds.
	for _, id := range ids {
		c := m.probeCache[id]
		if (!c.enabled && c.state == "disabled") || c.quotaKind == "" || len(c.quotaAgentKinds) == 0 {
			continue
		}
		if slices.Contains(c.quotaAgentKinds, target) {
			return c.quotaKind
		}
	}
	return ""
}

// CachedContextWindowForAgent returns the context window last reported by an
// enabled plugin's status_cmd for agentKind from in-memory probeCache without
// running subprocesses or touching disk.
func (m *LocalPluginManager) CachedContextWindowForAgent(agentKind string) contextWindowSpec {
	if m == nil {
		return contextWindowSpec{}
	}
	target := normalizeKindToken(agentKind)
	if target == "" {
		return contextWindowSpec{}
	}
	_, isBuiltin := kinds[target]

	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.probeCache) == 0 {
		return contextWindowSpec{}
	}
	ids := make([]string, 0, len(m.probeCache))
	for id := range m.probeCache {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		c := m.probeCache[id]
		if !c.enabled && c.state == "disabled" {
			continue
		}
		win := sanitizeContextWindowSpec(c.contextWindow, c.autoCompactWindow)
		if win.effectiveWindow() <= 0 {
			continue
		}
		if c.agentKind == target || (!isBuiltin && c.agentKind == "" && strings.ToLower(strings.TrimSpace(id)) == target) {
			return win
		}
	}
	return contextWindowSpec{}
}

func isSafePluginQuotaURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	return err == nil && u.Scheme == "https" && u.Host != ""
}

func normalizePluginQuotaWindows(raw []PluginQuotaWindow, secrets *SecretStore) []QuotaWindow {
	if len(raw) == 0 {
		return nil
	}
	out := make([]QuotaWindow, 0, len(raw))
	for i, w := range raw {
		if w.RemainingPct == nil && !w.Over {
			continue
		}
		pct := 0
		if w.RemainingPct != nil {
			if math.IsNaN(*w.RemainingPct) || math.IsInf(*w.RemainingPct, 0) {
				if !w.Over {
					continue
				}
			} else {
				pct = clampPct(int(math.Round(*w.RemainingPct)))
			}
		}
		model := strings.TrimSpace(w.Model)
		models := cleanQuotaModels(w.Models)
		id := strings.TrimSpace(w.ID)
		label := strings.TrimSpace(redactPluginText(secrets, w.Label))
		if id == "" {
			id = orStr(model, orStr(label, fmt.Sprintf("window-%d", i+1)))
		}
		if label == "" {
			label = id
		}
		label = clipWorkerSummaryRunes(label, 64)
		resetRaw := strings.TrimSpace(w.ResetAt)
		if resetRaw == "" {
			resetRaw = strings.TrimSpace(w.ResetsAt)
		}
		out = append(out, QuotaWindow{
			ID:           id,
			Label:        label,
			Model:        model,
			Models:       models,
			RemainingPct: pct,
			ResetsAt:     normalizeResetISO(resetRaw),
			Enforcing:    w.Enforcing,
			Over:         w.Over,
		})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// normalizePluginQuotaPayload converts an optional `quota` block from a local
// plugin's `status_cmd` JSON output into a normalized, PII-redacted AgentQuota.
func normalizePluginQuotaPayload(defaultKind, defaultName string, raw *PluginQuotaPayload, secrets *SecretStore, now time.Time) (AgentQuota, bool) {
	if raw == nil {
		return AgentQuota{}, false
	}
	kind := strings.ToLower(strings.TrimSpace(raw.Kind))
	if kind != "" {
		if canon, ok := kinds[kind]; ok {
			kind = canon
		} else if !pluginIDRe.MatchString(kind) || pluginReservedID[kind] {
			kind = ""
		}
	}
	if kind == "" {
		kind = strings.ToLower(strings.TrimSpace(defaultKind))
	}
	if kind == "" {
		return AgentQuota{}, false
	}

	name := strings.TrimSpace(redactPluginText(secrets, raw.Name))
	if name == "" {
		name = strings.TrimSpace(redactPluginText(secrets, defaultName))
	}
	if name == "" {
		name = kind
	}
	name = clipWorkerSummaryRunes(name, 48)

	plan := clipWorkerSummaryRunes(strings.TrimSpace(redactPluginText(secrets, raw.Plan)), 48)
	note := clipWorkerSummaryRunes(strings.TrimSpace(redactPluginText(secrets, raw.Note)), 160)
	linkText := clipWorkerSummaryRunes(strings.TrimSpace(redactPluginText(secrets, raw.LinkText)), 32)
	linkURL := strings.TrimSpace(raw.LinkURL)
	if linkURL != "" && !isSafePluginQuotaURL(linkURL) {
		linkURL = ""
		linkText = ""
	}

	updatedAt := now.UTC().Format(time.RFC3339)
	if parsed := normalizeResetISO(raw.UpdatedAt); parsed != nil {
		updatedAt = *parsed
	}

	var pools []QuotaPool
	if topWins := normalizePluginQuotaWindows(raw.Windows, secrets); len(topWins) > 0 {
		pools = append(pools, QuotaPool{
			Group:   "",
			Windows: topWins,
		})
	}
	for _, p := range raw.Pools {
		wins := normalizePluginQuotaWindows(p.Windows, secrets)
		if len(wins) == 0 {
			continue
		}
		group := clipWorkerSummaryRunes(strings.TrimSpace(redactPluginText(secrets, p.Group)), 64)
		pools = append(pools, QuotaPool{
			Group:       group,
			Models:      cleanQuotaModels(p.Models),
			CompactFull: p.CompactFull,
			Windows:     wins,
		})
	}

	status := strings.ToLower(strings.TrimSpace(raw.Status))
	switch status {
	case "ok", "degraded", "optin", "external", "error":
	case "unavailable", "failed", "timeout", "unreachable":
		if len(pools) > 0 {
			status = "ok"
		} else {
			status = "error"
		}
	case "over", "exhausted", "limited", "rate_limited":
		if len(pools) > 0 {
			status = "ok"
		} else {
			status = "degraded"
		}
	case "":
		switch {
		case len(pools) > 0:
			status = "ok"
		case linkURL != "":
			status = "external"
		case note != "" || plan != "":
			status = "degraded"
		default:
			return AgentQuota{}, false
		}
	default:
		if len(pools) > 0 {
			status = "ok"
		} else {
			status = "degraded"
		}
	}

	return AgentQuota{
		Kind:       kind,
		Name:       name,
		Plan:       plan,
		Status:     status,
		Source:     "plugin",
		UpdatedAt:  updatedAt,
		Note:       note,
		LinkText:   linkText,
		LinkURL:    linkURL,
		AgentKinds: mergeQuotaAgentKinds(kind, raw.AgentKinds),
		Pools:      pools,
	}, true
}

// CollectPluginQuotas probes all enabled local plugins that declare `status_cmd`
// and extracts any normalized `quota` payloads they report.
func (m *LocalPluginManager) CollectPluginQuotas(ctx context.Context, forceRefresh bool, now time.Time) []pluginQuotaProbeResult {
	if m == nil || strings.TrimSpace(m.collieDir) == "" {
		return nil
	}
	items, _ := m.discover()
	eligible := make([]*discoveredLocalPlugin, 0, len(items))
	for _, it := range items {
		if it.readOnly || it.meta.Disabled || it.permError != "" {
			continue
		}
		statusCmd, _, _, _, _ := m.effectiveCommands(&it.manifest)
		if len(statusCmd) == 0 {
			continue
		}
		eligible = append(eligible, it)
	}
	if len(eligible) == 0 {
		return nil
	}

	out := make([]pluginQuotaProbeResult, len(eligible))
	sem := make(chan struct{}, localPluginProbeConcurrency)
	var wg sync.WaitGroup
	for i, it := range eligible {
		wg.Add(1)
		go func(idx int, item *discoveredLocalPlugin) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			start := time.Now()
			agentKind, defKind, defName := m.pluginQuotaIdentity(item)
			probe := m.probeOne(ctx, item, forceRefresh)
			res := pluginQuotaProbeResult{
				PluginID: item.id,
				Kind:     defKind,
				Name:     defName,
				TimedOut: probe.timedOut,
				Duration: time.Since(start),
			}
			if probe.quota != nil {
				if ag, ok := normalizePluginQuotaPayload(defKind, defName, probe.quota, m.secrets, now); ok {
					if agentKind != "" {
						ag.AgentKinds = mergeQuotaAgentKinds(ag.Kind, ag.AgentKinds, []string{agentKind})
					}
					res.HasQuota = true
					res.Kind = ag.Kind
					res.Name = ag.Name
					res.Quota = ag
					out[idx] = res
					return
				}
			}
			if probe.state == "error" {
				res.ProbeFailed = true
				res.ErrNote = probe.errMsg
			}
			out[idx] = res
		}(i, it)
	}
	wg.Wait()
	return out
}

// CollectPluginQuotaByKind probes a specific enabled plugin matching `kind`
// (either its plugin ID, bridge agent ID, or declared quota_kind) and returns
// its normalized quota.
func (m *LocalPluginManager) CollectPluginQuotaByKind(ctx context.Context, kind string, forceRefresh bool, now time.Time) (pluginQuotaProbeResult, bool) {
	if m == nil || strings.TrimSpace(m.collieDir) == "" {
		return pluginQuotaProbeResult{}, false
	}
	target := strings.ToLower(strings.TrimSpace(kind))
	if target == "" {
		return pluginQuotaProbeResult{}, false
	}
	items, _ := m.discover()

	probeItem := func(it *discoveredLocalPlugin, extraAgentKind string) (pluginQuotaProbeResult, bool) {
		agentKind, defKind, defName := m.pluginQuotaIdentity(it)
		start := time.Now()
		probe := m.probeOne(ctx, it, forceRefresh)
		res := pluginQuotaProbeResult{
			PluginID: it.id,
			Kind:     defKind,
			Name:     defName,
			TimedOut: probe.timedOut,
			Duration: time.Since(start),
		}
		if probe.quota != nil {
			if ag, ok := normalizePluginQuotaPayload(defKind, defName, probe.quota, m.secrets, now); ok {
				var assoc []string
				if agentKind != "" {
					assoc = append(assoc, agentKind)
				}
				if extraAgentKind != "" {
					assoc = append(assoc, extraAgentKind)
				}
				if len(assoc) > 0 {
					ag.AgentKinds = mergeQuotaAgentKinds(ag.Kind, ag.AgentKinds, assoc)
				}
				res.HasQuota = true
				res.Kind = ag.Kind
				res.Name = ag.Name
				res.Quota = ag
				return res, true
			}
		}
		if probe.state == "error" {
			res.ProbeFailed = true
			res.ErrNote = probe.errMsg
			return res, true
		}
		return res, false
	}

	var redirectedQuotaKind string
	for _, it := range items {
		if it.readOnly || it.meta.Disabled || it.permError != "" {
			continue
		}
		agentKind, defKind, _ := m.pluginQuotaIdentity(it)
		matchesTarget := defKind == target || agentKind == target || strings.ToLower(strings.TrimSpace(it.id)) == target
		statusCmd, _, _, _, _ := m.effectiveCommands(&it.manifest)
		if len(statusCmd) == 0 {
			if matchesTarget && defKind != "" && defKind != target && redirectedQuotaKind == "" {
				redirectedQuotaKind = defKind
			}
			continue
		}
		if !matchesTarget {
			continue
		}
		return probeItem(it, "")
	}
	if redirectedQuotaKind != "" {
		for _, it := range items {
			if it.readOnly || it.meta.Disabled || it.permError != "" {
				continue
			}
			statusCmd, _, _, _, _ := m.effectiveCommands(&it.manifest)
			if len(statusCmd) == 0 {
				continue
			}
			agentKind, defKind, _ := m.pluginQuotaIdentity(it)
			if defKind == redirectedQuotaKind || agentKind == redirectedQuotaKind || strings.ToLower(strings.TrimSpace(it.id)) == redirectedQuotaKind {
				return probeItem(it, target)
			}
		}
	}
	return pluginQuotaProbeResult{}, false
}

// ---------------------------------------------------------------- Compatibility, upgrade diff, doctor & validate

// parsePluginSemver parses "0.3.5", "v0.3.5", "3.10", or "1.2.3-rc1" into [major, minor, patch].
// Returns ok=false for non-numeric versions like "dev", "legacy", or "".
func parsePluginSemver(raw string) ([3]int, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return [3]int{}, false
	}
	s = strings.TrimPrefix(s, "v")
	s = strings.TrimPrefix(s, "V")
	if idx := strings.IndexAny(s, "-+"); idx >= 0 {
		s = s[:idx]
	}
	parts := strings.Split(s, ".")
	if len(parts) < 2 || len(parts) > 3 {
		return [3]int{}, false
	}
	var out [3]int
	for i, p := range parts {
		if p == "" {
			return [3]int{}, false
		}
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return [3]int{}, false
		}
		out[i] = n
	}
	return out, true
}

func comparePluginSemver(a, b [3]int) int {
	for i := 0; i < 3; i++ {
		if a[i] < b[i] {
			return -1
		}
		if a[i] > b[i] {
			return 1
		}
	}
	return 0
}

func extractSemverFromOutput(raw string) string {
	m := localPluginVerExtract.FindStringSubmatch(raw)
	if len(m) < 3 {
		return ""
	}
	patch := "0"
	if len(m) >= 4 && m[3] != "" {
		patch = m[3]
	}
	return m[1] + "." + m[2] + "." + patch
}

func probePluginBinVersion(binPath string) string {
	if strings.TrimSpace(binPath) == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), localPluginBinProbeTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, binPath, "--version")
	configureCLIProcGroup(cmd)
	cmd.Env = sanitizePluginBaseEnv(os.Environ())
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &limitedWriter{w: &outBuf, max: 4096}
	cmd.Stderr = &limitedWriter{w: &errBuf, max: 4096}
	_ = cmd.Run()
	combined := strings.TrimSpace(outBuf.String() + "\n" + errBuf.String())
	return extractSemverFromOutput(combined)
}

func evaluatePluginCompat(mf *LocalPluginManifest, home string, osMismatchFail bool) LocalPluginCompatCheck {
	curVer := strings.TrimSpace(pluginCurrentVersionFn())
	if curVer == "" {
		curVer = "dev"
	}
	curOS := pluginCurrentOSFn()
	res := LocalPluginCompatCheck{
		Compatible:    true,
		CollieVersion: curVer,
		OS:            curOS,
	}
	addCheck := func(name, status, msg string) {
		res.Checks = append(res.Checks, LocalPluginCheckItem{
			Name:    name,
			Status:  status,
			Message: msg,
		})
		if status == "fail" {
			res.Compatible = false
		}
	}

	// 1. min_collie_version check
	if reqVer := strings.TrimSpace(mf.MinCollieVersion); reqVer != "" {
		want, okWant := parsePluginSemver(reqVer)
		have, okHave := parsePluginSemver(curVer)
		switch {
		case !okWant:
			addCheck("min_collie_version", "fail", fmt.Sprintf("invalid min_collie_version %q", reqVer))
		case !okHave:
			addCheck("min_collie_version", "warn", fmt.Sprintf("requires collie >= %s (current build %q; skipped)", reqVer, curVer))
		case comparePluginSemver(have, want) < 0:
			addCheck("min_collie_version", "fail", fmt.Sprintf("requires collie >= %s (current is %s)", reqVer, curVer))
		default:
			addCheck("min_collie_version", "ok", fmt.Sprintf("collie %s >= %s", curVer, reqVer))
		}
	}

	if mf.Requires == nil {
		return res
	}

	// 2. requires.os check
	if len(mf.Requires.OS) > 0 {
		if slices.Contains(mf.Requires.OS, curOS) {
			addCheck("requires.os", "ok", fmt.Sprintf("os %s supported (%s)", curOS, strings.Join(mf.Requires.OS, ", ")))
		} else {
			status := "warn"
			if osMismatchFail {
				status = "fail"
			}
			addCheck("requires.os", status, fmt.Sprintf("current os %s not in requires.os [%s]", curOS, strings.Join(mf.Requires.OS, ", ")))
		}
	}

	// 3. requires.bins check (also collect resolved paths for min_versions)
	resolvedBins := map[string]string{}
	checkedBins := map[string]bool{}
	for _, bin := range mf.Requires.Bins {
		checkedBins[bin] = true
		found := pluginLookPathFn(bin, home)
		if found == "" {
			addCheck("requires.bin:"+bin, "fail", fmt.Sprintf("required command %q not found in PATH", bin))
			continue
		}
		resolvedBins[bin] = found
		addCheck("requires.bin:"+bin, "ok", fmt.Sprintf("%s (%s)", bin, displayPathInHome(home, found)))
	}

	// 4. requires.min_versions check
	if len(mf.Requires.MinVersions) > 0 {
		keys := make([]string, 0, len(mf.Requires.MinVersions))
		for k := range mf.Requires.MinVersions {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, bin := range keys {
			minVerStr := mf.Requires.MinVersions[bin]
			found := resolvedBins[bin]
			if found == "" && !checkedBins[bin] {
				found = pluginLookPathFn(bin, home)
			}
			if found == "" {
				if !checkedBins[bin] {
					addCheck("requires.min_version:"+bin, "fail", fmt.Sprintf("required command %q (>= %s) not found in PATH", bin, minVerStr))
				}
				continue
			}
			want, okWant := parsePluginSemver(minVerStr)
			if !okWant {
				addCheck("requires.min_version:"+bin, "fail", fmt.Sprintf("invalid min_version %q for %s", minVerStr, bin))
				continue
			}
			gotStr := pluginProbeBinVersionFn(found)
			got, okGot := parsePluginSemver(gotStr)
			if !okGot {
				addCheck("requires.min_version:"+bin, "warn", fmt.Sprintf("could not detect %s version (required >= %s)", bin, minVerStr))
				continue
			}
			if comparePluginSemver(got, want) < 0 {
				addCheck("requires.min_version:"+bin, "fail", fmt.Sprintf("%s version %s < required %s", bin, gotStr, minVerStr))
			} else {
				addCheck("requires.min_version:"+bin, "ok", fmt.Sprintf("%s %s >= %s", bin, gotStr, minVerStr))
			}
		}
	}

	return res
}

func collectAllManifestCommands(mf *LocalPluginManifest) map[string][]string {
	cmds := map[string][]string{}
	if mf == nil {
		return cmds
	}
	add := func(name string, argv []string) {
		if len(argv) > 0 {
			cmds[name] = slices.Clone(argv)
		}
	}
	add("install_cmd", mf.InstallCmd)
	add("update_cmd", mf.UpdateCmd)
	add("uninstall_cmd", mf.UninstallCmd)
	add("start_cmd", mf.StartCmd)
	add("stop_cmd", mf.StopCmd)
	add("restart_cmd", mf.RestartCmd)
	add("status_cmd", mf.StatusCmd)
	add("doctor_cmd", mf.DoctorCmd)
	if mf.Logs != nil && mf.Logs.Type == "cmd" {
		add("logs_cmd", mf.Logs.Cmd)
	}
	if mf.Agent != nil && strings.TrimSpace(mf.Agent.Command) != "" {
		argv := append([]string{strings.TrimSpace(mf.Agent.Command)}, mf.Agent.Args...)
		add("agent.command", argv)
	}
	if mf.Provider != nil {
		add("provider.probe_cmd", mf.Provider.Probe.Cmd)
		if mf.Provider.ReposCmd != nil {
			add("provider.repos_cmd", mf.Provider.ReposCmd.Cmd)
		}
		add("provider.poll_cmd", mf.Provider.PollCmd)
		add("provider.sample_cmd", mf.Provider.SampleCmd)
		if mf.Provider.CommentCmd != nil {
			add("provider.comment_cmd", mf.Provider.CommentCmd.Cmd)
		}
	}
	for plat, ov := range mf.Platforms {
		if ov == nil {
			continue
		}
		prefix := "platforms." + plat + "."
		add(prefix+"start_cmd", ov.StartCmd)
		add(prefix+"stop_cmd", ov.StopCmd)
		add(prefix+"restart_cmd", ov.RestartCmd)
		add(prefix+"status_cmd", ov.StatusCmd)
		if ov.Logs != nil && ov.Logs.Type == "cmd" {
			add(prefix+"logs_cmd", ov.Logs.Cmd)
		}
	}
	return cmds
}

func accessLevelRank(access string) int {
	switch strings.ToLower(strings.TrimSpace(access)) {
	case "read_only":
		return 1
	case "read_write":
		return 2
	default:
		return 0
	}
}

func writeConfirmationStrict(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "owner_only", "required", "always":
		return true
	default:
		return false
	}
}

func sliceAddedItems(oldList, newList []string) []string {
	var added []string
	for _, item := range newList {
		if !slices.Contains(oldList, item) {
			added = append(added, item)
		}
	}
	sort.Strings(added)
	return added
}

func (m *LocalPluginManager) computePluginManifestDiff(oldMF, newMF *LocalPluginManifest) *LocalPluginUpdateDiff {
	diff := &LocalPluginUpdateDiff{}
	if oldMF == nil || newMF == nil {
		return diff
	}

	// 1. Compare executable commands (top-level & platform overrides).
	oldCmds := collectAllManifestCommands(oldMF)
	newCmds := collectAllManifestCommands(newMF)
	keySet := map[string]bool{}
	for k := range oldCmds {
		keySet[k] = true
	}
	for k := range newCmds {
		keySet[k] = true
	}
	keys := make([]string, 0, len(keySet))
	for k := range keySet {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	for _, k := range keys {
		oldArgv := oldCmds[k]
		newArgv := newCmds[k]
		switch {
		case len(oldArgv) == 0 && len(newArgv) > 0:
			diff.HasChanges = true
			diff.RequiresConfirmation = true
			diff.Changes = append(diff.Changes, LocalPluginUpdateDiffChange{
				Category: "command_added",
				Field:    k,
				Severity: "high",
				Summary:  fmt.Sprintf("added executable command %s: %s", k, strings.Join(newArgv, " ")),
				After:    slices.Clone(newArgv),
			})
		case len(oldArgv) > 0 && len(newArgv) > 0 && !slices.Equal(oldArgv, newArgv):
			diff.HasChanges = true
			diff.RequiresConfirmation = true
			diff.Changes = append(diff.Changes, LocalPluginUpdateDiffChange{
				Category: "command_changed",
				Field:    k,
				Severity: "high",
				Summary:  fmt.Sprintf("modified command %s: %s -> %s", k, strings.Join(oldArgv, " "), strings.Join(newArgv, " ")),
				Before:   slices.Clone(oldArgv),
				After:    slices.Clone(newArgv),
			})
		case len(oldArgv) > 0 && len(newArgv) == 0:
			diff.HasChanges = true
			diff.Changes = append(diff.Changes, LocalPluginUpdateDiffChange{
				Category: "command_removed",
				Field:    k,
				Severity: "info",
				Summary:  fmt.Sprintf("removed command %s", k),
				Before:   slices.Clone(oldArgv),
			})
		}
	}

	// 2. Compare permissions (access, hub_scopes, network, write_confirmation).
	var oldPerm, newPerm LocalPluginPermissions
	if oldMF.Permissions != nil {
		oldPerm = *oldMF.Permissions
	}
	if newMF.Permissions != nil {
		newPerm = *newMF.Permissions
	}

	if oldPerm.Access != newPerm.Access {
		diff.HasChanges = true
		beforeLabel := orStr(oldPerm.Access, "(unspecified)")
		afterLabel := orStr(newPerm.Access, "(unspecified)")
		if newPerm.Access == "read_write" && accessLevelRank(newPerm.Access) > accessLevelRank(oldPerm.Access) {
			diff.RequiresConfirmation = true
			diff.Changes = append(diff.Changes, LocalPluginUpdateDiffChange{
				Category: "permission_escalated",
				Field:    "permissions.access",
				Severity: "high",
				Summary:  fmt.Sprintf("permission access escalated: %s -> %s", beforeLabel, afterLabel),
				Before:   []string{beforeLabel},
				After:    []string{afterLabel},
			})
		} else {
			diff.Changes = append(diff.Changes, LocalPluginUpdateDiffChange{
				Category: "permission_changed",
				Field:    "permissions.access",
				Severity: "info",
				Summary:  fmt.Sprintf("permission access changed: %s -> %s", beforeLabel, afterLabel),
				Before:   []string{beforeLabel},
				After:    []string{afterLabel},
			})
		}
	}

	addedScopes := sliceAddedItems(oldPerm.HubScopes, newPerm.HubScopes)
	removedScopes := sliceAddedItems(newPerm.HubScopes, oldPerm.HubScopes)
	if len(addedScopes) > 0 {
		diff.HasChanges = true
		diff.RequiresConfirmation = true
		diff.Changes = append(diff.Changes, LocalPluginUpdateDiffChange{
			Category: "permission_escalated",
			Field:    "permissions.hub_scopes",
			Severity: "high",
			Summary:  fmt.Sprintf("added hub scopes: %s", strings.Join(addedScopes, ", ")),
			Before:   slices.Clone(oldPerm.HubScopes),
			After:    slices.Clone(newPerm.HubScopes),
		})
	} else if len(removedScopes) > 0 {
		diff.HasChanges = true
		diff.Changes = append(diff.Changes, LocalPluginUpdateDiffChange{
			Category: "permission_changed",
			Field:    "permissions.hub_scopes",
			Severity: "info",
			Summary:  fmt.Sprintf("removed hub scopes: %s", strings.Join(removedScopes, ", ")),
			Before:   slices.Clone(oldPerm.HubScopes),
			After:    slices.Clone(newPerm.HubScopes),
		})
	}

	addedNet := sliceAddedItems(oldPerm.Network, newPerm.Network)
	removedNet := sliceAddedItems(newPerm.Network, oldPerm.Network)
	if len(addedNet) > 0 {
		diff.HasChanges = true
		diff.RequiresConfirmation = true
		diff.Changes = append(diff.Changes, LocalPluginUpdateDiffChange{
			Category: "permission_escalated",
			Field:    "permissions.network",
			Severity: "medium",
			Summary:  fmt.Sprintf("added network domains: %s", strings.Join(addedNet, ", ")),
			Before:   slices.Clone(oldPerm.Network),
			After:    slices.Clone(newPerm.Network),
		})
	} else if len(removedNet) > 0 {
		diff.HasChanges = true
		diff.Changes = append(diff.Changes, LocalPluginUpdateDiffChange{
			Category: "permission_changed",
			Field:    "permissions.network",
			Severity: "info",
			Summary:  fmt.Sprintf("removed network domains: %s", strings.Join(removedNet, ", ")),
			Before:   slices.Clone(oldPerm.Network),
			After:    slices.Clone(newPerm.Network),
		})
	}

	if oldPerm.WriteConfirmation != newPerm.WriteConfirmation {
		diff.HasChanges = true
		beforeWC := orStr(oldPerm.WriteConfirmation, "(unspecified)")
		afterWC := orStr(newPerm.WriteConfirmation, "(unspecified)")
		if writeConfirmationStrict(oldPerm.WriteConfirmation) && !writeConfirmationStrict(newPerm.WriteConfirmation) {
			diff.RequiresConfirmation = true
			diff.Changes = append(diff.Changes, LocalPluginUpdateDiffChange{
				Category: "permission_escalated",
				Field:    "permissions.write_confirmation",
				Severity: "high",
				Summary:  fmt.Sprintf("write_confirmation relaxed: %s -> %s", beforeWC, afterWC),
				Before:   []string{beforeWC},
				After:    []string{afterWC},
			})
		} else {
			diff.Changes = append(diff.Changes, LocalPluginUpdateDiffChange{
				Category: "permission_changed",
				Field:    "permissions.write_confirmation",
				Severity: "info",
				Summary:  fmt.Sprintf("write_confirmation changed: %s -> %s", beforeWC, afterWC),
				Before:   []string{beforeWC},
				After:    []string{afterWC},
			})
		}
	}

	// 3. Compare web_url (external link target).
	oldWebURL := strings.TrimSpace(oldMF.WebURL)
	newWebURL := strings.TrimSpace(newMF.WebURL)
	if oldWebURL != newWebURL {
		diff.HasChanges = true
		switch {
		case oldWebURL == "":
			diff.Changes = append(diff.Changes, LocalPluginUpdateDiffChange{
				Category: "web_url_added",
				Field:    "web_url",
				Severity: "info",
				Summary:  fmt.Sprintf("added web_url: %s", newWebURL),
				After:    []string{newWebURL},
			})
		case newWebURL == "":
			diff.Changes = append(diff.Changes, LocalPluginUpdateDiffChange{
				Category: "web_url_removed",
				Field:    "web_url",
				Severity: "info",
				Summary:  fmt.Sprintf("removed web_url: %s", oldWebURL),
				Before:   []string{oldWebURL},
			})
		default:
			diff.Changes = append(diff.Changes, LocalPluginUpdateDiffChange{
				Category: "web_url_changed",
				Field:    "web_url",
				Severity: "medium",
				Summary:  fmt.Sprintf("modified web_url: %s -> %s", oldWebURL, newWebURL),
				Before:   []string{oldWebURL},
				After:    []string{newWebURL},
			})
		}
	}

	return diff
}

func (m *LocalPluginManager) checkCommandExecutable(cmdName string, rawArgv []string, pluginDir, cfgPath string, missingIsFail bool) LocalPluginCheckItem {
	argv, err := m.expandArgv(rawArgv, pluginDir, cfgPath, nil)
	if err != nil {
		return LocalPluginCheckItem{Name: "cmd:" + cmdName, Status: "fail", Message: err.Error()}
	}
	exe := argv[0]
	if strings.Contains(exe, string(os.PathSeparator)) {
		fi, serr := os.Stat(exe)
		if serr != nil {
			return LocalPluginCheckItem{Name: "cmd:" + cmdName, Status: "fail", Message: fmt.Sprintf("executable %s not found: %v", m.displayPath(exe), serr)}
		}
		if fi.IsDir() {
			return LocalPluginCheckItem{Name: "cmd:" + cmdName, Status: "fail", Message: fmt.Sprintf("executable %s is a directory", m.displayPath(exe))}
		}
		if fi.Mode().Perm()&0o022 != 0 {
			return LocalPluginCheckItem{Name: "cmd:" + cmdName, Status: "fail", Message: fmt.Sprintf("insecure permissions (%#o) on %s; run chmod go-w", fi.Mode().Perm(), m.displayPath(exe))}
		}
		return LocalPluginCheckItem{Name: "cmd:" + cmdName, Status: "ok", Message: m.displayPath(exe)}
	}
	found := pluginLookPathFn(exe, m.home)
	if found == "" {
		st := "warn"
		if missingIsFail {
			st = "fail"
		}
		return LocalPluginCheckItem{Name: "cmd:" + cmdName, Status: st, Message: fmt.Sprintf("command %q not found in PATH", exe)}
	}
	return LocalPluginCheckItem{Name: "cmd:" + cmdName, Status: "ok", Message: fmt.Sprintf("%s (%s)", exe, m.displayPath(found))}
}

func (m *LocalPluginManager) doctorOne(ctx context.Context, it *discoveredLocalPlugin) LocalPluginDoctorReport {
	rep := LocalPluginDoctorReport{
		ID:         it.id,
		Name:       it.manifest.Name,
		Kind:       it.manifest.Kind,
		Version:    it.manifest.Version,
		InstallDir: m.displayPath(it.dir),
		ReadOnly:   it.readOnly,
		Healthy:    true,
	}
	add := func(item LocalPluginCheckItem) {
		rep.Checks = append(rep.Checks, item)
		if item.Status == "fail" {
			rep.Healthy = false
		}
	}

	// 1. Manifest & file permissions
	if it.permError != "" {
		add(LocalPluginCheckItem{Name: "manifest_perms", Status: "fail", Message: redactPluginText(m.secrets, it.permError)})
	} else {
		sv := it.manifest.SchemaVersion
		if sv == 0 {
			sv = 1
		}
		if it.readOnly {
			add(LocalPluginCheckItem{Name: "manifest", Status: "ok", Message: fmt.Sprintf("legacy read-only projection (%s)", it.legacySource)})
		} else {
			add(LocalPluginCheckItem{Name: "manifest", Status: "ok", Message: fmt.Sprintf("schema v%d (%s)", sv, m.displayPath(it.manifestPath))})
		}
	}

	// 2. Permissions metadata
	if !it.readOnly {
		if it.manifest.Permissions != nil {
			var parts []string
			if it.manifest.Permissions.Access != "" {
				parts = append(parts, "access="+it.manifest.Permissions.Access)
			}
			if len(it.manifest.Permissions.HubScopes) > 0 {
				parts = append(parts, "scopes="+strings.Join(it.manifest.Permissions.HubScopes, ","))
			}
			if len(it.manifest.Permissions.Network) > 0 {
				parts = append(parts, "network="+strings.Join(it.manifest.Permissions.Network, ","))
			}
			if it.manifest.Permissions.WriteConfirmation != "" {
				parts = append(parts, "write_confirm="+it.manifest.Permissions.WriteConfirmation)
			}
			if len(parts) > 0 {
				add(LocalPluginCheckItem{Name: "permissions", Status: "ok", Message: strings.Join(parts, " ")})
			} else if it.manifest.SchemaVersion >= 2 {
				add(LocalPluginCheckItem{Name: "permissions", Status: "warn", Message: "v2 manifest permissions block is empty"})
			}
		} else if it.manifest.SchemaVersion >= 2 {
			add(LocalPluginCheckItem{Name: "permissions", Status: "warn", Message: "v2 manifest omits permissions declaration"})
		}
	}

	// 3. Compatibility & prerequisites (min_collie_version, requires.os, requires.bins, requires.min_versions)
	compat := evaluatePluginCompat(&it.manifest, m.home, true)
	for _, c := range compat.Checks {
		add(c)
	}

	// 4. Executable checks for declared commands
	if !it.readOnly {
		cfgPath, _ := m.resolveConfigPath(it)
		cmds := m.collectPreviewCommands(&it.manifest)
		cmdNames := make([]string, 0, len(cmds))
		for k := range cmds {
			cmdNames = append(cmdNames, k)
		}
		sort.Strings(cmdNames)
		for _, k := range cmdNames {
			add(m.checkCommandExecutable(k, cmds[k], it.resolvedDir, cfgPath, true))
		}
	}

	// 5. Required config / secrets check
	if !it.readOnly && len(it.manifest.ConfigSchema) > 0 {
		cfgResp, err := m.GetConfig(it.id)
		if err != nil {
			add(LocalPluginCheckItem{Name: "config", Status: "fail", Message: redactPluginText(m.secrets, err.Error())})
		} else {
			var missing []string
			for _, f := range it.manifest.ConfigSchema {
				if !f.Required {
					continue
				}
				if f.Type == "secret" {
					if !cfgResp.SecretSet[f.Key] {
						missing = append(missing, f.Key+" (secret)")
					}
					continue
				}
				v, ok := cfgResp.Values[f.Key]
				if !ok || v == nil || fmt.Sprint(v) == "" || fmt.Sprint(v) == "[]" {
					missing = append(missing, f.Key)
				}
			}
			if len(missing) > 0 {
				add(LocalPluginCheckItem{Name: "config", Status: "warn", Message: "missing required config: " + strings.Join(missing, ", ")})
			} else {
				add(LocalPluginCheckItem{Name: "config", Status: "ok", Message: fmt.Sprintf("%d schema field(s) ready", len(it.manifest.ConfigSchema))})
			}
		}
	}

	// 6. Live status probe
	probe := m.probeOne(ctx, it, true)
	switch probe.state {
	case "connected":
		add(LocalPluginCheckItem{Name: "probe", Status: "ok", Message: orStr(probe.summary, "running")})
	case "error":
		add(LocalPluginCheckItem{Name: "probe", Status: "fail", Message: orStr(probe.errMsg, orStr(probe.summary, "probe error"))})
	default:
		add(LocalPluginCheckItem{Name: "probe", Status: "warn", Message: fmt.Sprintf("%s (%s)", probe.state, orStr(probe.summary, "inactive"))})
	}

	// 7. Optional doctor_cmd
	if !it.readOnly && it.permError == "" && len(it.manifest.DoctorCmd) > 0 {
		stdout, stderr, exitCode, rerr := m.runPluginCmd(ctx, it, it.manifest.DoctorCmd, localPluginActionTimeout, nil)
		if rerr == nil && exitCode == 0 {
			msg := firstRedactedLine(m.secrets, stdout, 160)
			if msg == "" {
				msg = "doctor_cmd passed"
			}
			add(LocalPluginCheckItem{Name: "doctor_cmd", Status: "ok", Message: msg})
		} else {
			msg := firstRedactedLine(m.secrets, stderr, 180)
			if msg == "" {
				msg = firstRedactedLine(m.secrets, stdout, 180)
			}
			if msg == "" && rerr != nil {
				msg = redactPluginText(m.secrets, rerr.Error())
			}
			add(LocalPluginCheckItem{Name: "doctor_cmd", Status: "fail", Message: orStr(msg, fmt.Sprintf("exit code %d", exitCode))})
		}
	}

	// 8. Legacy duplicate warning
	if it.duplicateWarning != "" {
		add(LocalPluginCheckItem{Name: "duplicate", Status: "warn", Message: it.duplicateWarning})
	}

	return rep
}

// Doctor diagnoses one installed plugin (when targetID != "") or all installed plugins.
func (m *LocalPluginManager) Doctor(ctx context.Context, targetID string) (LocalPluginDoctorResponse, error) {
	curVer := strings.TrimSpace(pluginCurrentVersionFn())
	if curVer == "" {
		curVer = "dev"
	}
	resp := LocalPluginDoctorResponse{
		CollieVersion: curVer,
		OS:            pluginCurrentOSFn(),
		Reports:       []LocalPluginDoctorReport{},
		Healthy:       true,
	}

	targetID = strings.TrimSpace(targetID)
	if targetID != "" {
		it, err := m.findByID(targetID)
		if err != nil {
			return LocalPluginDoctorResponse{}, err
		}
		rep := m.doctorOne(ctx, it)
		resp.Reports = append(resp.Reports, rep)
		resp.Healthy = rep.Healthy
		return resp, nil
	}

	items, errs := m.discover()
	if len(errs) > 0 {
		resp.Errors = errs
		resp.Healthy = false
	}
	for _, it := range items {
		rep := m.doctorOne(ctx, it)
		resp.Reports = append(resp.Reports, rep)
		if !rep.Healthy {
			resp.Healthy = false
		}
	}
	return resp, nil
}

func knownLocalPluginManifestKeys() map[string]bool {
	t := reflect.TypeOf(LocalPluginManifest{})
	keys := make(map[string]bool, t.NumField())
	for i := 0; i < t.NumField(); i++ {
		tag := t.Field(i).Tag.Get("json")
		name, _, _ := strings.Cut(tag, ",")
		if name != "" && name != "-" {
			keys[name] = true
		}
	}
	return keys
}

func validateOnePluginDir(dir, collieDir, home string, strict bool) LocalPluginValidateResult {
	cleanDir := filepath.Clean(dir)
	if abs, err := filepath.Abs(cleanDir); err == nil {
		cleanDir = abs
	}
	mfPath := filepath.Join(cleanDir, "plugin.json")
	res := LocalPluginValidateResult{
		Dir:          displayPathInHome(home, cleanDir),
		ManifestPath: displayPathInHome(home, mfPath),
		Valid:        true,
		Strict:       strict,
	}
	add := func(name, status, msg string) {
		res.Checks = append(res.Checks, LocalPluginCheckItem{Name: name, Status: status, Message: msg})
		if status == "fail" {
			res.Valid = false
		}
	}

	fi, err := os.Stat(mfPath)
	if err != nil {
		add("manifest_file", "fail", fmt.Sprintf("cannot read plugin.json: %v", err))
		return res
	}
	if !fi.Mode().IsRegular() {
		add("manifest_file", "fail", "plugin.json is not a regular file")
		return res
	}
	if fi.Size() > localPluginMaxManifestBytes {
		add("manifest_file", "fail", fmt.Sprintf("plugin.json too large (%d bytes; max %d)", fi.Size(), localPluginMaxManifestBytes))
		return res
	}
	if fi.Mode().Perm()&0o022 != 0 {
		add("manifest_perms", "fail", fmt.Sprintf("plugin.json has insecure permissions (%#o); run chmod go-w", fi.Mode().Perm()))
	} else {
		add("manifest_perms", "ok", fmt.Sprintf("mode %#o", fi.Mode().Perm()))
	}

	raw, err := os.ReadFile(mfPath)
	if err != nil {
		add("manifest_file", "fail", err.Error())
		return res
	}

	// Check unknown top-level JSON keys (warn normally, fail under --strict).
	var rawMap map[string]json.RawMessage
	if err := json.Unmarshal(raw, &rawMap); err != nil {
		add("json_syntax", "fail", "invalid JSON: "+err.Error())
		return res
	}
	known := knownLocalPluginManifestKeys()
	var unknownKeys []string
	for k := range rawMap {
		if !known[k] {
			unknownKeys = append(unknownKeys, k)
		}
	}
	sort.Strings(unknownKeys)
	if len(unknownKeys) > 0 {
		st := "warn"
		if strict {
			st = "fail"
		}
		add("unknown_fields", st, "unrecognized manifest fields: "+strings.Join(unknownKeys, ", "))
	}

	var mf LocalPluginManifest
	if err := json.Unmarshal(raw, &mf); err != nil {
		add("manifest_schema", "fail", "parse plugin.json: "+err.Error())
		return res
	}
	if err := validateLocalPluginManifest(&mf, ""); err != nil {
		add("manifest_schema", "fail", err.Error())
		return res
	}

	sv := mf.SchemaVersion
	if sv == 0 {
		sv = 1
	}
	res.ID = mf.ID
	res.Name = mf.Name
	res.Kind = mf.Kind
	res.Version = mf.Version
	res.SchemaVersion = sv
	add("manifest_schema", "ok", fmt.Sprintf("id=%s kind=%s version=%s schema=v%d", mf.ID, mf.Kind, mf.Version, sv))

	// Manifest v2 recommendations / strict checks.
	if sv >= 2 {
		if mf.Permissions == nil || mf.Permissions.Access == "" {
			st := "warn"
			if strict {
				st = "fail"
			}
			add("permissions", st, "schema_version 2 should declare permissions.access (read_only | read_write)")
		} else {
			add("permissions", "ok", "access="+mf.Permissions.Access)
		}
		if mf.MinCollieVersion == "" {
			add("min_collie_version", "warn", "min_collie_version is recommended for schema_version 2")
		}
	} else if mf.Permissions != nil {
		add("permissions", "ok", "access="+orStr(mf.Permissions.Access, "(unspecified)"))
	}

	// Validate referenced sub-files (provider_file / agent_file).
	mgr := newLocalPluginManager(collieDir, home, nil, nil, nil)
	if mf.ProviderFile != "" {
		p, err := mgr.resolveSubSpecPath(mf.ProviderFile, cleanDir)
		if err != nil {
			add("provider_file", "fail", err.Error())
		} else if _, err := loadCLIProvider(p); err != nil {
			add("provider_file", "fail", err.Error())
		} else {
			add("provider_file", "ok", displayPathInHome(home, p))
		}
	}
	if mf.AgentFile != "" {
		p, err := mgr.resolveSubSpecPath(mf.AgentFile, cleanDir)
		if err != nil {
			add("agent_file", "fail", err.Error())
		} else if _, err := loadAgentPluginFile(p); err != nil {
			add("agent_file", "fail", err.Error())
		} else {
			add("agent_file", "ok", displayPathInHome(home, p))
		}
	}

	// Compatibility and prerequisite checks (min_collie_version, requires.os, requires.bins, requires.min_versions).
	compat := evaluatePluginCompat(&mf, home, strict)
	for _, c := range compat.Checks {
		add(c.Name, c.Status, c.Message)
	}

	// Check local command executables referenced by the manifest.
	cfgPath := filepath.Join(cleanDir, "config.json")
	if mf.ConfigFile != "" {
		cfgPath = mgr.resolvePlaceholderPath(mf.ConfigFile, cleanDir, cfgPath)
	}
	cmds := mgr.collectPreviewCommands(&mf)
	cmdNames := make([]string, 0, len(cmds))
	for k := range cmds {
		cmdNames = append(cmdNames, k)
	}
	sort.Strings(cmdNames)
	for _, k := range cmdNames {
		addItem := mgr.checkCommandExecutable(k, cmds[k], cleanDir, cfgPath, false)
		add(addItem.Name, addItem.Status, addItem.Message)
	}

	return res
}

// ValidatePluginDir validates a single local plugin directory (plugin.json) or
// a multi-plugin pack directory (collie-plugins.json).
func ValidatePluginDir(dir, collieDir, home string, strict bool) ([]LocalPluginValidateResult, error) {
	if strings.TrimSpace(dir) == "" {
		dir = "."
	}
	if (dir == "~" || strings.HasPrefix(dir, "~/")) && home != "" {
		dir = expandIn(home, dir)
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	fi, err := os.Stat(absDir)
	if err != nil {
		return nil, fmt.Errorf("cannot access %s: %w", dir, err)
	}
	if !fi.IsDir() {
		return nil, fmt.Errorf("%s is not a directory", dir)
	}

	if _, err := os.Stat(filepath.Join(absDir, "plugin.json")); err == nil {
		return []LocalPluginValidateResult{validateOnePluginDir(absDir, collieDir, home, strict)}, nil
	}

	packPath := filepath.Join(absDir, "collie-plugins.json")
	raw, err := os.ReadFile(packPath)
	if err != nil {
		return []LocalPluginValidateResult{validateOnePluginDir(absDir, collieDir, home, strict)}, nil
	}
	if len(raw) > localPluginMaxManifestBytes {
		return nil, errors.New("collie-plugins.json is too large")
	}
	var pack localPluginPackManifest
	if err := json.Unmarshal(raw, &pack); err != nil {
		return nil, fmt.Errorf("parse collie-plugins.json: %w", err)
	}
	if len(pack.Plugins) == 0 {
		return nil, errors.New("collie-plugins.json lists no plugins")
	}
	if len(pack.Plugins) > localPluginMaxPackCount {
		return nil, fmt.Errorf("too many plugins in pack (max %d)", localPluginMaxPackCount)
	}
	results := make([]LocalPluginValidateResult, 0, len(pack.Plugins))
	for _, rel := range pack.Plugins {
		rel = strings.TrimSpace(rel)
		if rel == "" || filepath.IsAbs(rel) || hasPathTraversalSegment(rel) {
			return nil, fmt.Errorf("invalid plugin path %q in collie-plugins.json", rel)
		}
		full := filepath.Clean(filepath.Join(absDir, rel))
		if !isWithinDir(full, absDir) {
			return nil, fmt.Errorf("plugin path %q escapes pack root", rel)
		}
		results = append(results, validateOnePluginDir(filepath.Dir(full), collieDir, home, strict))
	}
	return results, nil
}
