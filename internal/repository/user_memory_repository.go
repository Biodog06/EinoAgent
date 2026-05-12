package repository

import (
	"context"
	"errors"
	"pai-smart-go/internal/model"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// UserMemoryRepository 持久化用户长期记忆与生成状态。
type UserMemoryRepository interface {
	BatchInsert(ctx context.Context, memories []*model.UserMemory) error
	UpdateContent(ctx context.Context, id uint64, content string) error
	DeleteByIDs(ctx context.Context, ids []uint64) error
	ListByUser(ctx context.Context, userID uint) ([]model.UserMemory, error)
	GetByID(ctx context.Context, id uint64) (*model.UserMemory, error)
	MarkAudited(ctx context.Context, ids []uint64, audited int8) error

	GetState(ctx context.Context, userID uint) (*model.UserMemoryState, error)
	UpsertState(ctx context.Context, state *model.UserMemoryState) error
	IncrementTurnCount(ctx context.Context, userID uint, now time.Time) error
	ListEligibleForTrigger(ctx context.Context, idleBefore time.Time, fullMinTurns, incrTurns int, incrBefore time.Time) ([]model.UserMemoryState, error)
	AcquirePendingLock(ctx context.Context, userID uint, batchID string) (bool, error)
	ReleasePendingLock(ctx context.Context, userID uint, batchID string) error
	BackfillStateFromUsers(ctx context.Context) error
}

type userMemoryRepository struct {
	db *gorm.DB
}

func NewUserMemoryRepository(db *gorm.DB) UserMemoryRepository {
	return &userMemoryRepository{db: db}
}

func (r *userMemoryRepository) BatchInsert(ctx context.Context, memories []*model.UserMemory) error {
	if len(memories) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).CreateInBatches(memories, 50).Error
}

func (r *userMemoryRepository) UpdateContent(ctx context.Context, id uint64, content string) error {
	return r.db.WithContext(ctx).
		Model(&model.UserMemory{}).
		Where("id = ?", id).
		Updates(map[string]interface{}{
			"content": content,
			"version": gorm.Expr("version + 1"),
		}).Error
}

func (r *userMemoryRepository) DeleteByIDs(ctx context.Context, ids []uint64) error {
	if len(ids) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Where("id IN ?", ids).Delete(&model.UserMemory{}).Error
}

func (r *userMemoryRepository) ListByUser(ctx context.Context, userID uint) ([]model.UserMemory, error) {
	var memories []model.UserMemory
	err := r.db.WithContext(ctx).
		Where("user_id = ?", userID).
		Order("category ASC, id ASC").
		Find(&memories).Error
	return memories, err
}

func (r *userMemoryRepository) GetByID(ctx context.Context, id uint64) (*model.UserMemory, error) {
	var m model.UserMemory
	if err := r.db.WithContext(ctx).First(&m, id).Error; err != nil {
		return nil, err
	}
	return &m, nil
}

func (r *userMemoryRepository) MarkAudited(ctx context.Context, ids []uint64, audited int8) error {
	if len(ids) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).
		Model(&model.UserMemory{}).
		Where("id IN ?", ids).
		Update("audited", audited).Error
}

func (r *userMemoryRepository) GetState(ctx context.Context, userID uint) (*model.UserMemoryState, error) {
	var s model.UserMemoryState
	err := r.db.WithContext(ctx).Where("user_id = ?", userID).First(&s).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &s, nil
}

func (r *userMemoryRepository) UpsertState(ctx context.Context, state *model.UserMemoryState) error {
	return r.db.WithContext(ctx).
		Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "user_id"}},
			DoUpdates: clause.AssignmentColumns([]string{"turn_count", "last_full_at", "last_incr_at", "last_active_at", "full_done", "pending_task_batch_id"}),
		}).
		Create(state).Error
}

func (r *userMemoryRepository) IncrementTurnCount(ctx context.Context, userID uint, now time.Time) error {
	res := r.db.WithContext(ctx).
		Model(&model.UserMemoryState{}).
		Where("user_id = ?", userID).
		Updates(map[string]interface{}{
			"turn_count":     gorm.Expr("turn_count + 1"),
			"last_active_at": now,
		})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		state := &model.UserMemoryState{
			UserID:       userID,
			TurnCount:    1,
			LastActiveAt: &now,
		}
		return r.db.WithContext(ctx).
			Clauses(clause.OnConflict{
				Columns: []clause.Column{{Name: "user_id"}},
				DoUpdates: clause.Assignments(map[string]interface{}{
					"turn_count":     gorm.Expr("turn_count + 1"),
					"last_active_at": now,
				}),
			}).
			Create(state).Error
	}
	return nil
}

func (r *userMemoryRepository) ListEligibleForTrigger(ctx context.Context, idleBefore time.Time, fullMinTurns, incrTurns int, incrBefore time.Time) ([]model.UserMemoryState, error) {
	var rows []model.UserMemoryState
	err := r.db.WithContext(ctx).
		Where("(pending_task_batch_id IS NULL OR pending_task_batch_id = '')").
		Where("last_active_at IS NOT NULL AND last_active_at < ?", idleBefore).
		Where(
			r.db.
				Where("full_done = 0 AND turn_count >= ?", fullMinTurns).
				Or("full_done = 1 AND turn_count >= ?", incrTurns).
				Or("full_done = 1 AND last_incr_at IS NOT NULL AND last_incr_at < ?", incrBefore),
		).
		Find(&rows).Error
	return rows, err
}

func (r *userMemoryRepository) AcquirePendingLock(ctx context.Context, userID uint, batchID string) (bool, error) {
	res := r.db.WithContext(ctx).
		Model(&model.UserMemoryState{}).
		Where("user_id = ? AND (pending_task_batch_id IS NULL OR pending_task_batch_id = '')", userID).
		Update("pending_task_batch_id", batchID)
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected == 1, nil
}

func (r *userMemoryRepository) ReleasePendingLock(ctx context.Context, userID uint, batchID string) error {
	return r.db.WithContext(ctx).
		Model(&model.UserMemoryState{}).
		Where("user_id = ? AND pending_task_batch_id = ?", userID, batchID).
		Update("pending_task_batch_id", "").Error
}

func (r *userMemoryRepository) BackfillStateFromUsers(ctx context.Context) error {
	return r.db.WithContext(ctx).Exec(
		"INSERT IGNORE INTO user_memory_state (user_id, turn_count, full_done) SELECT id, 0, 0 FROM users",
	).Error
}
