package model

import "time"

const (
	MemoryCategoryProfile    = "profile"
	MemoryCategoryPreference = "preference"
	MemoryCategoryFact       = "fact"
	MemoryCategoryFeedback   = "feedback"
)

const (
	MemoryAuditPending  = int8(0)
	MemoryAuditApproved = int8(1)
	MemoryAuditRevised  = int8(2)
)

// UserMemory 是单条长期记忆条目。
type UserMemory struct {
	ID          uint64    `gorm:"primaryKey;autoIncrement;column:id"`
	UserID      uint      `gorm:"not null;column:user_id;index:idx_user_category,priority:1"`
	Category    string    `gorm:"type:varchar(32);not null;column:category;index:idx_user_category,priority:2"`
	Content     string    `gorm:"type:text;not null;column:content"`
	SourceRange string    `gorm:"type:varchar(64);column:source_range"`
	Confidence  float32   `gorm:"default:1.0;column:confidence"`
	Audited     int8      `gorm:"default:0;column:audited"`
	Version     int       `gorm:"default:1;column:version"`
	CreatedAt   time.Time `gorm:"autoCreateTime;column:created_at"`
	UpdatedAt   time.Time `gorm:"autoUpdateTime;column:updated_at"`
}

func (UserMemory) TableName() string {
	return "user_memories"
}

// UserMemoryState 记录用户层面的记忆生成状态。
type UserMemoryState struct {
	UserID              uint       `gorm:"primaryKey;column:user_id"`
	TurnCount           int        `gorm:"default:0;column:turn_count"`
	LastFullAt          *time.Time `gorm:"column:last_full_at"`
	LastIncrAt          *time.Time `gorm:"column:last_incr_at"`
	LastActiveAt        *time.Time `gorm:"column:last_active_at"`
	FullDone            int8       `gorm:"default:0;column:full_done"`
	PendingTaskBatchID  string     `gorm:"type:varchar(64);column:pending_task_batch_id"`
}

func (UserMemoryState) TableName() string {
	return "user_memory_state"
}
