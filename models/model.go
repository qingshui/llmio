package models

import (
	"net/http"
	"time"

	"gorm.io/gorm"
	"llmio/consts"
)

type Provider struct {
	gorm.Model
	Name         string
	Type         string
	Config       string
	Console      string // 控制台地址
	Proxy        string // HTTP 代理地址
	ErrorMatcher string // 响应体错误识别规则，多行或分号分隔 sample
	Status       *bool  // 是否启用
}

type AnthropicConfig struct {
	BaseUrl string `json:"base_url"`
	ApiKey  string `json:"api_key"`
	Version string `json:"version"`
}

type Model struct {
	gorm.Model
	Name         string
	Remark       string
	MaxRetry     int    // 重试次数限制
	TimeOut      int    // 超时时间 单位秒
	Strategy     string // 负载均衡策略 默认 lottery
	Breaker      *bool  // 是否开启熔断
	DisplayOrder int    // 模型展示顺序，值越大越靠前
	Sticky       *bool  // 是否开启 IP 亲和性调度
	StickyTTL    int    // 粘性缓存秒数，0 表示用默认常量
}

type ModelWithProvider struct {
	gorm.Model
	ModelID          uint
	ProviderModel    string
	ProviderID       uint
	ToolCall         *bool             // 能否接受带有工具调用的请求
	StructuredOutput *bool             // 能否接受带有结构化输出的请求
	Image            *bool             // 能否接受带有图片的请求(视觉)
	WithHeader       *bool             // 是否透传header
	Status           *bool             // 是否启用
	CustomerHeaders  map[string]string `gorm:"serializer:json"` // 自定义headers
	ExtraBody        map[string]any    `gorm:"serializer:json"` // 额外请求体参数
	Weight           int
	Priority         int // 优先级，数字越大越优先；仅 priority 策略下分层降级
	MaxInputTokens   int `gorm:"default:0"` // 最大输入 token 数，0 表示不限制
	MaxImagePixels   int `gorm:"default:0"` // 请求图片总像素上限，0 表示不限制
	InputPrice       *float64
	CacheReadPrice   *float64
	OutputPrice      *float64
	Currency         string
}

type ChatLog struct {
	ID        uint      `gorm:"primarykey"`
	CreatedAt time.Time `gorm:"index:idx_chat_logs_created_at_tokens,priority:1;index:idx_chat_logs_range_stats,priority:1"`
	UpdatedAt time.Time
	// 覆盖索引 (created_at, deleted_at, total_tokens)：统计接口免回表；deleted_at 单列索引已废弃（优化器误选且仅 ~17 条软删除记录）
	DeletedAt     gorm.DeletedAt `gorm:"index:idx_chat_logs_created_at_tokens,priority:2"`
	Name          string         `gorm:"index;index:idx_chat_logs_range_stats,priority:2"`
	TraceID       string         `gorm:"index"`
	ProviderModel string         `gorm:"index"`
	ProviderName  string         `gorm:"index"`
	Status        string         `gorm:"index"` // error or success
	Style         string         // 类型
	UserAgent     string         `gorm:"index"` // 用户代理
	RemoteIP      string         // 访问ip
	AuthKeyID     uint           `gorm:"index:idx_chat_logs_auth_key_id_tokens,priority:1;index:idx_chat_logs_range_stats,priority:3"` // 使用的AuthKey ID
	SessionID     string         `gorm:"index"` // 请求体中的session_id
	ChatIO        bool           // 是否开启IO记录
	Image         bool           // 请求是否带有图片输入
	ImagePixels   int            // 请求内嵌图片总像素

	Error          string        // if status is error, this field will be set
	Retry          int           // 重试次数
	ProxyTime      time.Duration // 代理耗时
	FirstChunkTime time.Duration // 首个chunk耗时
	ChunkTime      time.Duration // chunk耗时
	Tps            float64
	Size           int // 响应大小 字节
	Usage
	InputPrice     float64 `json:"input_price"`
	CacheReadPrice float64 `json:"cache_read_price"`
	OutputPrice    float64 `json:"output_price"`
	Currency       string  `json:"currency"`
}

func (l ChatLog) WithError(err error) ChatLog {
	l.Error = err.Error()
	l.Status = consts.StatusError
	return l
}

type Usage struct {
	PromptTokens        int64               `json:"prompt_tokens"`
	CompletionTokens    int64               `json:"completion_tokens"`
	TotalTokens         int64               `json:"total_tokens" gorm:"index:idx_chat_logs_created_at_tokens,priority:3;index:idx_chat_logs_auth_key_id_tokens,priority:2;index:idx_chat_logs_range_stats,priority:4"`
	PromptTokensDetails PromptTokensDetails `json:"prompt_tokens_details" gorm:"serializer:json"`
}

type PromptTokensDetails struct {
	CachedTokens int64 `json:"cached_tokens"`
	AudioTokens  int64 `json:"audio_tokens"`
}

type ChatIO struct {
	gorm.Model
	LogId uint
}

type OutputUnion struct {
	OfString      string
	OfStringArray []string `gorm:"serializer:json"`
}

type ReqMeta struct {
	UserAgent string // 用户代理
	RemoteIP  string // 访问ip
	Header    http.Header
}

type AuthKey struct {
	gorm.Model
	Name   string // 项目名称
	Key    string
	Status *bool // 是否启用
	IOLog  *bool // 是否记录IO
	Debug  *bool // 是否记录DEBUG日志(完整请求/响应)
	// ImageAutoRoute 带图请求自动路由开关：开启后该项目的带图请求在原模型接不住时，
	// 自动改选允许列表内支持图像的模型；关闭则不做图片模型自动选择
	ImageAutoRoute *bool
	// Deprecated: 已被 ProviderPriorities 取代。仅保留列映射供启动迁移读取一次，json:"-" 使其不再出现在 API 响应中
	PreferredProviderID *uint `json:"-"`
	// 有序 provider 优先级列表：列表内按序优先、失败按序降级；未列入的排在列表之后，按各自全局 Priority 兜底
	ProviderPriorities []uint     `gorm:"serializer:json"`
	AllowAll           *bool      // 是否允许所有模型
	Models             []string   `gorm:"serializer:json"` // 允许的模型列表
	ExpiresAt          *time.Time // nil=永不过期，有值=具体过期时间
	UsageCount         int64      // 使用次数统计
	LastUsedAt         *time.Time // 最后使用时间
}
