package model

import "time"

const (
	BlockTypeUserMessage      = "user_message"
	BlockTypeAssistantMessage = "assistant_message"
	BlockTypeToolCall         = "tool_call"
	BlockTypeToolResult       = "tool_result"
)

const (
	BlockStateActive     = "active"
	BlockStateCompressed = "compressed"
	BlockStateDeleted    = "deleted"
)

// ContextBlock 是 context_blocks 表的 GORM model，存储块元数据。
type ContextBlock struct {
	ID            uint64    `gorm:"primaryKey;autoIncrement;column:id"`
	UserID        uint      `gorm:"not null;column:user_id;uniqueIndex:uk_user_block,priority:1;index:idx_user_state,priority:1"`
	BlockID       int       `gorm:"not null;column:block_id;uniqueIndex:uk_user_block,priority:2"`
	Type          string    `gorm:"type:varchar(32);not null;column:type"`
	State         string    `gorm:"type:varchar(16);not null;default:active;column:state;index:idx_user_state,priority:2"`
	TokenEstimate int       `gorm:"default:0;column:token_estimate"`
	ContentPath   string    `gorm:"type:varchar(255);column:content_path"`
	Summary       string    `gorm:"type:text;column:summary"`
	ToolName      string    `gorm:"type:varchar(64);column:tool_name"`
	CreatedAt     time.Time `gorm:"autoCreateTime;column:created_at"`
	UpdatedAt     time.Time `gorm:"autoUpdateTime;column:updated_at"`
}

func (ContextBlock) TableName() string { return "context_blocks" }

// ViewBlock 是视图中的单个块，存储在 Redis 中。
type ViewBlock struct {
	BlockID int    `json:"block_id"`
	Type    string `json:"type"`
	State   string `json:"state"`
	Content string `json:"content,omitempty"`  // active 时有值
	Summary string `json:"summary,omitempty"`  // compressed 时有值
	Ref     string `json:"ref,omitempty"`       // compressed/deleted 时有值，如 "#3"
}

// DiskBlock 是落盘的完整块内容。
type DiskBlock struct {
	BlockID   int       `json:"block_id"`
	UserID    uint      `json:"user_id"`
	Type      string    `json:"type"`
	ToolName  string    `json:"tool_name,omitempty"`
	Content   string    `json:"content"`
	CreatedAt time.Time `json:"created_at"`
}
