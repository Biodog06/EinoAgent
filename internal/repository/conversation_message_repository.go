package repository

import (
	"context"
	"fmt"
	"pai-smart-go/internal/model"

	"gorm.io/gorm"
)

// ConversationMessageRepository 持久化对话消息，供长期记忆生成模块读取。
type ConversationMessageRepository interface {
	AppendTurn(ctx context.Context, userID uint, userMsg, assistantMsg string) (int, error)
	LoadAllByUser(ctx context.Context, userID uint) ([]model.ConversationMessage, error)
	LoadRange(ctx context.Context, userID uint, fromTurn, toTurn int) ([]model.ConversationMessage, error)
	GetMaxTurnIndex(ctx context.Context, userID uint) (int, error)
}

type conversationMessageRepository struct {
	db *gorm.DB
}

func NewConversationMessageRepository(db *gorm.DB) ConversationMessageRepository {
	return &conversationMessageRepository{db: db}
}

func (r *conversationMessageRepository) AppendTurn(ctx context.Context, userID uint, userMsg, assistantMsg string) (int, error) {
	var nextTurn int
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var maxTurn int
		row := tx.Raw("SELECT COALESCE(MAX(turn_index), -1) FROM conversation_messages WHERE user_id = ?", userID).Row()
		if err := row.Scan(&maxTurn); err != nil {
			return fmt.Errorf("scan max turn: %w", err)
		}
		userTurn := maxTurn + 1
		assistantTurn := maxTurn + 2
		rows := []model.ConversationMessage{
			{UserID: userID, Role: "user", Content: userMsg, TurnIndex: userTurn},
			{UserID: userID, Role: "assistant", Content: assistantMsg, TurnIndex: assistantTurn},
		}
		if err := tx.Create(&rows).Error; err != nil {
			return fmt.Errorf("insert messages: %w", err)
		}
		nextTurn = assistantTurn
		return nil
	})
	if err != nil {
		return 0, err
	}
	return nextTurn, nil
}

func (r *conversationMessageRepository) LoadAllByUser(ctx context.Context, userID uint) ([]model.ConversationMessage, error) {
	var msgs []model.ConversationMessage
	err := r.db.WithContext(ctx).
		Where("user_id = ?", userID).
		Order("turn_index ASC").
		Find(&msgs).Error
	return msgs, err
}

func (r *conversationMessageRepository) LoadRange(ctx context.Context, userID uint, fromTurn, toTurn int) ([]model.ConversationMessage, error) {
	var msgs []model.ConversationMessage
	err := r.db.WithContext(ctx).
		Where("user_id = ? AND turn_index >= ? AND turn_index <= ?", userID, fromTurn, toTurn).
		Order("turn_index ASC").
		Find(&msgs).Error
	return msgs, err
}

func (r *conversationMessageRepository) GetMaxTurnIndex(ctx context.Context, userID uint) (int, error) {
	var maxTurn int
	row := r.db.WithContext(ctx).Raw(
		"SELECT COALESCE(MAX(turn_index), -1) FROM conversation_messages WHERE user_id = ?", userID,
	).Row()
	if err := row.Scan(&maxTurn); err != nil {
		return -1, err
	}
	return maxTurn, nil
}
