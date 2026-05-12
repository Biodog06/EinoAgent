package model

import "time"

// ConversationMessage 持久化每轮聊天消息，作为长期记忆生成的素材。
type ConversationMessage struct {
	ID        uint64    `gorm:"primaryKey;autoIncrement;column:id"`
	UserID    uint      `gorm:"not null;column:user_id;uniqueIndex:uk_user_turn,priority:1;index:idx_user_created,priority:1"`
	Role      string    `gorm:"type:varchar(16);not null;column:role"`
	Content   string    `gorm:"type:mediumtext;not null;column:content"`
	TurnIndex int       `gorm:"not null;column:turn_index;uniqueIndex:uk_user_turn,priority:2"`
	CreatedAt time.Time `gorm:"autoCreateTime;column:created_at;index:idx_user_created,priority:2"`
}

func (ConversationMessage) TableName() string {
	return "conversation_messages"
}
