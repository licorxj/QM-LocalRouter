// Package models 对应 Python 端 app/models/（10 张表，列名/类型/默认值逐列对齐）。
//
// 兼容性约定：
//   - 仅对缺失的表执行 AutoMigrate；存量表由 database 包的 ALTER 兼容网补列，
//     绝不让 GORM 对 Python 建的表做重建。
//   - 时间列统一使用 types.LocalTime，落库格式与 SQLAlchemy 一致。
//   - 布尔列在 SQLite 中即 INTEGER 0/1，两种后端互通。
package models

import (
	"gorm.io/gorm"

	"github.com/licorxj/localrouter/internal/types"
)

// 时间戳由各模型的 BeforeCreate/BeforeUpdate 钩子填充，实现见 time_stamps.go。

// Provider 对应 providers 表。
type Provider struct {
	ID                int    `gorm:"primaryKey;autoIncrement;column:id" json:"id"`
	Name              string `gorm:"column:name;size:100;notNull;unique" json:"name"`
	Protocol          string `gorm:"column:protocol;size:20;notNull;default:openai" json:"protocol"`
	BaseURL           string `gorm:"column:base_url;size:500;notNull" json:"base_url"`
	AuthType          string `gorm:"column:auth_type;size:20;default:api_key" json:"auth_type"` // api_key / oauth profile id
	KeyStrategy       string `gorm:"column:key_strategy;size:20;default:round_robin" json:"key_strategy"`
	KeySwitchMode     string `gorm:"column:key_switch_mode;size:20;default:none" json:"key_switch_mode"`
	KeyRPMThreshold   int    `gorm:"column:key_rpm_threshold;default:0" json:"key_rpm_threshold"`
	KeyCountThreshold int    `gorm:"column:key_count_threshold;default:0" json:"key_count_threshold"`
	Description       string `gorm:"column:description;type:text" json:"description"`
	Icon              string `gorm:"column:icon;size:500;default:''" json:"icon"`
	Homepage          string `gorm:"column:homepage;size:500;default:''" json:"homepage"`
	IsActive          bool   `gorm:"column:is_active;default:true" json:"is_active"`
	CreatedAt         types.LocalTime `gorm:"column:created_at" json:"created_at"`
	UpdatedAt         types.LocalTime `gorm:"column:updated_at" json:"updated_at"`
}

func (Provider) TableName() string  { return "providers" }
func (p *Provider) BeforeCreate(tx *gorm.DB) error { stampCreate(p); return nil }
func (p *Provider) BeforeUpdate(tx *gorm.DB) error { stampUpdate(p); return nil }

// ApiKey 对应 api_keys 表。key_value/oauth_refresh 为 Fernet 密文。
type ApiKey struct {
	ID              int             `gorm:"primaryKey;autoIncrement;column:id" json:"id"`
	ProviderID      int             `gorm:"column:provider_id;notNull;index" json:"provider_id"`
	KeyValue        string          `gorm:"column:key_value;size:500;notNull" json:"-"` // 密文不出 API
	Alias           string          `gorm:"column:alias;size:100;default:''" json:"alias"`
	Status          string          `gorm:"column:status;size:20;default:active" json:"status"` // active/inactive/expired/rate_limited
	Weight          int             `gorm:"column:weight;default:1" json:"weight"`
	FailCount       int             `gorm:"column:fail_count;default:0" json:"fail_count"`
	LastFailureKind string          `gorm:"column:last_failure_kind;size:20;default:''" json:"last_failure_kind"`
	CooldownUntil   int64           `gorm:"column:cooldown_until;default:0" json:"cooldown_until"` // unix 秒
	LastCheckAt     *types.LocalTime `gorm:"column:last_check_at" json:"last_check_at"`
	OAuthProfile    string          `gorm:"column:oauth_profile;size:50;default:''" json:"oauth_profile"`
	OAuthRefresh    string          `gorm:"column:oauth_refresh;type:text;default:''" json:"-"`
	OAuthExpiresAt  int64           `gorm:"column:oauth_expires_at;default:0" json:"oauth_expires_at"`
	QuotaCache      string          `gorm:"column:quota_cache;type:text;default:''" json:"quota_cache"`
	QuotaFetchedAt  int64           `gorm:"column:quota_fetched_at;default:0" json:"quota_fetched_at"`
	LastUsedAt      *types.LocalTime `gorm:"column:last_used_at" json:"last_used_at"`
	LastError       *string         `gorm:"column:last_error;type:text" json:"last_error"`
	CreatedAt       types.LocalTime `gorm:"column:created_at" json:"created_at"`
}

func (ApiKey) TableName() string  { return "api_keys" }
func (k *ApiKey) BeforeCreate(tx *gorm.DB) error { stampCreate(k); return nil }

// ModelRow 对应 models 表（Model 与 Go 关键字冲突，取名 ModelRow）。
type ModelRow struct {
	ID             int     `gorm:"primaryKey;autoIncrement;column:id" json:"id"`
	ProviderID     int     `gorm:"column:provider_id;notNull;index" json:"provider_id"`
	ModelID        string  `gorm:"column:model_id;size:200;notNull" json:"model_id"`
	DisplayName    string  `gorm:"column:display_name;size:200;default:''" json:"display_name"`
	IsActive       bool    `gorm:"column:is_active;default:true" json:"is_active"`
	IsMultimodal   bool    `gorm:"column:is_multimodal;default:false" json:"is_multimodal"`
	ModelType      string  `gorm:"column:model_type;size:20;default:text" json:"model_type"`
	ModelTypes     string  `gorm:"column:model_types;size:120;default:''" json:"model_types"`
	SupportsVision bool    `gorm:"column:supports_vision;default:false" json:"supports_vision"`
	SupportsSearch bool    `gorm:"column:supports_search;default:false" json:"supports_search"`
	SupportsTools  bool    `gorm:"column:supports_tools;default:false" json:"supports_tools"`
	CapVersion     int     `gorm:"column:cap_version;default:2" json:"cap_version"`
	ContextWindow  *int    `gorm:"column:context_window" json:"context_window"`
	Temperature    *float64 `gorm:"column:temperature" json:"temperature"`
	PriceInput     *float64 `gorm:"column:price_input" json:"price_input"`
	PriceOutput    *float64 `gorm:"column:price_output" json:"price_output"`
	Status         string  `gorm:"column:status;size:20;default:untested" json:"status"`
	LastError      string  `gorm:"column:last_error;size:500;default:''" json:"last_error"`
	CreatedAt      types.LocalTime `gorm:"column:created_at" json:"created_at"`
}

func (ModelRow) TableName() string { return "models" }
func (m *ModelRow) BeforeCreate(tx *gorm.DB) error { stampCreate(m); return nil }

// Strategy / StrategyRule 对应 strategies / strategy_rules 表。
type Strategy struct {
	ID                int    `gorm:"primaryKey;autoIncrement;column:id" json:"id"`
	Name              string `gorm:"column:name;size:100;notNull;unique" json:"name"`
	Description       string `gorm:"column:description;type:text" json:"description"`
	LBStrategy        string `gorm:"column:lb_strategy;size:20;default:round_robin" json:"lb_strategy"`
	KeyStrategy       string `gorm:"column:key_strategy;size:20;default:round_robin" json:"key_strategy"`
	KeySwitchMode     string `gorm:"column:key_switch_mode;size:20;default:none" json:"key_switch_mode"`
	KeyRPMThreshold   int    `gorm:"column:key_rpm_threshold;default:0" json:"key_rpm_threshold"`
	KeyCountThreshold int    `gorm:"column:key_count_threshold;default:0" json:"key_count_threshold"`
	RuleTokenThreshold int   `gorm:"column:rule_token_threshold;default:0" json:"rule_token_threshold"`
	RuleTokenPeriod   string `gorm:"column:rule_token_period;size:20;default:per_day" json:"rule_token_period"`
	IsActive          bool   `gorm:"column:is_active;default:true" json:"is_active"`
	Timeout           int    `gorm:"column:timeout;default:120" json:"timeout"`
	RetryCount        int    `gorm:"column:retry_count;default:2" json:"retry_count"`
	CreatedAt         types.LocalTime `gorm:"column:created_at" json:"created_at"`
	UpdatedAt         types.LocalTime `gorm:"column:updated_at" json:"updated_at"`
}

func (Strategy) TableName() string  { return "strategies" }
func (s *Strategy) BeforeCreate(tx *gorm.DB) error { stampCreate(s); return nil }
func (s *Strategy) BeforeUpdate(tx *gorm.DB) error { stampUpdate(s); return nil }

type StrategyRule struct {
	ID         int  `gorm:"primaryKey;autoIncrement;column:id" json:"id"`
	StrategyID int  `gorm:"column:strategy_id;notNull;index" json:"strategy_id"`
	ProviderID int  `gorm:"column:provider_id;notNull" json:"provider_id"`
	ModelID    int  `gorm:"column:model_id;notNull" json:"model_id"`
	Priority   int  `gorm:"column:priority;default:0" json:"priority"`
	Weight     int  `gorm:"column:weight;default:1" json:"weight"`
	IsActive   bool `gorm:"column:is_active;default:true" json:"is_active"`
}

func (StrategyRule) TableName() string { return "strategy_rules" }

// RequestLog 对应 request_logs 表。
type RequestLog struct {
	ID               int    `gorm:"primaryKey;autoIncrement;column:id" json:"id"`
	ClientIP         string `gorm:"column:client_ip;size:64;default:''" json:"client_ip"`
	StrategyID       *int   `gorm:"column:strategy_id" json:"strategy_id"`
	ProviderID       *int   `gorm:"column:provider_id" json:"provider_id"`
	ApiKeyID         *int   `gorm:"column:api_key_id" json:"api_key_id"`
	ModelUsed        string `gorm:"column:model_used;size:200;default:''" json:"model_used"`
	RequestBody      string `gorm:"column:request_body;type:text;default:''" json:"request_body"`
	StatusCode       *int   `gorm:"column:status_code" json:"status_code"`
	LatencyMs        *int   `gorm:"column:latency_ms" json:"latency_ms"`
	IsStream         bool   `gorm:"column:is_stream;default:false" json:"is_stream"`
	PromptTokens     int    `gorm:"column:prompt_tokens;default:0" json:"prompt_tokens"`
	CompletionTokens int    `gorm:"column:completion_tokens;default:0" json:"completion_tokens"`
	TotalTokens      int    `gorm:"column:total_tokens;default:0" json:"total_tokens"`
	ErrorMessage     *string `gorm:"column:error_message;type:text" json:"error_message"`
	CreatedAt        types.LocalTime `gorm:"column:created_at" json:"created_at"`
}

func (RequestLog) TableName() string { return "request_logs" }
func (l *RequestLog) BeforeCreate(tx *gorm.DB) error { stampCreate(l); return nil }

// RotationState 对应 rotation_states 表（轮询计数跨重启持久化）。
type RotationState struct {
	Scope     string          `gorm:"primaryKey;column:scope;size:100" json:"scope"`
	RRIndex   int             `gorm:"column:rr_index;notNull;default:0" json:"rr_index"`
	UpdatedAt types.LocalTime `gorm:"column:updated_at" json:"updated_at"`
}

func (RotationState) TableName() string { return "rotation_states" }
func (r *RotationState) BeforeCreate(tx *gorm.DB) error { stampCreate(r); return nil }
func (r *RotationState) BeforeUpdate(tx *gorm.DB) error { stampUpdate(r); return nil }

// ClientKey 对应 client_keys 表（入站虚拟密钥）。
type ClientKey struct {
	ID         int             `gorm:"primaryKey;autoIncrement;column:id" json:"id"`
	Name       string          `gorm:"column:name;size:100;default:''" json:"name"`
	KeyValue   string          `gorm:"column:key_value;size:120;notNull;unique" json:"key_value"`
	IsActive   bool            `gorm:"column:is_active;default:true" json:"is_active"`
	CreatedAt  types.LocalTime `gorm:"column:created_at" json:"created_at"`
	LastUsedAt *types.LocalTime `gorm:"column:last_used_at" json:"last_used_at"`
}

func (ClientKey) TableName() string { return "client_keys" }
func (k *ClientKey) BeforeCreate(tx *gorm.DB) error { stampCreate(k); return nil }

// ScheduledTask / ScheduledTaskRun 对应 scheduled_tasks / scheduled_task_runs 表。
type ScheduledTask struct {
	ID               int             `gorm:"primaryKey;autoIncrement;column:id" json:"id"`
	Name             string          `gorm:"column:name;size:120;notNull;default:''" json:"name"`
	PluginID         string          `gorm:"column:plugin_id;size:120;notNull;default:'';index" json:"plugin_id"`
	ParamsJSON       string          `gorm:"column:params_json;type:text;notNull;default:''" json:"params"`
	AccountIDsJSON   string          `gorm:"column:account_ids_json;type:text;notNull;default:''" json:"account_ids"`
	AllAccounts      bool            `gorm:"column:all_accounts;notNull;default:false" json:"all_accounts"`
	ScheduleType     string          `gorm:"column:schedule_type;size:16;notNull;default:cron" json:"schedule_type"` // cron/interval/once
	CronExpr         string          `gorm:"column:cron_expr;size:120;notNull;default:''" json:"cron_expr"`
	IntervalMinutes  int             `gorm:"column:interval_minutes;notNull;default:60" json:"interval_minutes"`
	RunAt            string          `gorm:"column:run_at;size:32;notNull;default:''" json:"run_at"`
	Enabled          bool            `gorm:"column:enabled;notNull;default:true" json:"enabled"`
	LastRunAt        *types.LocalTime `gorm:"column:last_run_at" json:"last_run_at"`
	NextRunAt        string          `gorm:"column:next_run_at;size:64;notNull;default:''" json:"next_run_at"`
	LastOK           *bool           `gorm:"column:last_ok" json:"last_ok"`
	CreatedAt        types.LocalTime `gorm:"column:created_at" json:"created_at"`
	UpdatedAt        types.LocalTime `gorm:"column:updated_at" json:"updated_at"`
}

func (ScheduledTask) TableName() string { return "scheduled_tasks" }
func (t *ScheduledTask) BeforeCreate(tx *gorm.DB) error { stampCreate(t); return nil }
func (t *ScheduledTask) BeforeUpdate(tx *gorm.DB) error { stampUpdate(t); return nil }

type ScheduledTaskRun struct {
	ID          int             `gorm:"primaryKey;autoIncrement;column:id" json:"id"`
	TaskID      int             `gorm:"column:task_id;notNull;index" json:"task_id"`
	TaskName    string          `gorm:"column:task_name;size:120;notNull;default:''" json:"task_name"`
	PluginID    string          `gorm:"column:plugin_id;size:120;notNull;default:''" json:"plugin_id"`
	Trigger     string          `gorm:"column:trigger;size:16;notNull;default:cron" json:"trigger"`
	AccountID   string          `gorm:"column:account_id;size:120;notNull;default:''" json:"account_id"`
	AccountName string          `gorm:"column:account_name;size:120;notNull;default:''" json:"account_name"`
	OK          bool            `gorm:"column:ok;notNull;default:false" json:"ok"`
	Result      string          `gorm:"column:result;type:text;notNull;default:''" json:"result"`
	Error       string          `gorm:"column:error;size:500;notNull;default:''" json:"error"`
	Elapsed     float64         `gorm:"column:elapsed;notNull;default:0" json:"elapsed"`
	FiredAt     types.LocalTime `gorm:"column:fired_at" json:"fired_at"`
}

func (ScheduledTaskRun) TableName() string { return "scheduled_task_runs" }
func (r *ScheduledTaskRun) BeforeCreate(tx *gorm.DB) error { stampCreate(r); return nil }

// Conversation 对应 conversations 表。
type Conversation struct {
	ID           int             `gorm:"primaryKey;autoIncrement;column:id" json:"id"`
	Title        string          `gorm:"column:title;size:200;default:'New Chat'" json:"title"`
	StrategyName string          `gorm:"column:strategy_name;size:200;default:''" json:"strategy_name"`
	ChatMode     string          `gorm:"column:chat_mode;size:20;default:strategy" json:"chat_mode"`
	StreamMode   bool            `gorm:"column:stream_mode;default:true" json:"stream_mode"`
	ModelUsed    string          `gorm:"column:model_used;size:200;default:''" json:"model_used"`
	ProviderUsed string          `gorm:"column:provider_used;size:200;default:''" json:"provider_used"`
	Messages     string          `gorm:"column:messages;type:text;default:'[]'" json:"messages"`
	CreatedAt    types.LocalTime `gorm:"column:created_at" json:"created_at"`
	UpdatedAt    types.LocalTime `gorm:"column:updated_at" json:"updated_at"`
}

func (Conversation) TableName() string { return "conversations" }
func (c *Conversation) BeforeCreate(tx *gorm.DB) error { stampCreate(c); return nil }
func (c *Conversation) BeforeUpdate(tx *gorm.DB) error { stampUpdate(c); return nil }

// AllModels 返回全部需要建表的模型（建表顺序按外键依赖）。
func AllModels() []any {
	return []any{
		&Provider{}, &ApiKey{}, &ModelRow{}, &Strategy{}, &StrategyRule{},
		&RequestLog{}, &RotationState{}, &ClientKey{},
		&ScheduledTask{}, &ScheduledTaskRun{}, &Conversation{},
	}
}
