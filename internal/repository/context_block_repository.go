package repository

import (
	"context"
	"encoding/json"
	"fmt"
	"pai-smart-go/internal/model"
	"time"

	"github.com/go-redis/redis/v8"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	viewKeyPrefix    = "ctx:view:"
	blockSeqPrefix   = "ctx:block_seq:"
	viewTTL          = 7 * 24 * time.Hour
)

// ContextBlockRepository 管理上下文块的 MySQL 元数据和 Redis 视图。
type ContextBlockRepository interface {
	NextBlockID(ctx context.Context, userID uint) (int, error)
	InsertBlock(ctx context.Context, block *model.ContextBlock) error
	UpdateBlockState(ctx context.Context, userID uint, blockID int, state, summary string) error
	GetBlock(ctx context.Context, userID uint, blockID int) (*model.ContextBlock, error)
	ListActiveByUser(ctx context.Context, userID uint) ([]model.ContextBlock, error)

	SaveView(ctx context.Context, userID uint, view []model.ViewBlock) error
	LoadView(ctx context.Context, userID uint) ([]model.ViewBlock, error)
}

type contextBlockRepository struct {
	db    *gorm.DB
	redis *redis.Client
}

func NewContextBlockRepository(db *gorm.DB, redisClient *redis.Client) ContextBlockRepository {
	return &contextBlockRepository{db: db, redis: redisClient}
}

func (r *contextBlockRepository) NextBlockID(ctx context.Context, userID uint) (int, error) {
	key := fmt.Sprintf("%s%d", blockSeqPrefix, userID)
	val, err := r.redis.Incr(ctx, key).Result()
	if err != nil {
		return 0, err
	}
	r.redis.Expire(ctx, key, viewTTL)
	return int(val), nil
}

func (r *contextBlockRepository) InsertBlock(ctx context.Context, block *model.ContextBlock) error {
	return r.db.WithContext(ctx).
		Clauses(clause.OnConflict{DoNothing: true}).
		Create(block).Error
}

func (r *contextBlockRepository) UpdateBlockState(ctx context.Context, userID uint, blockID int, state, summary string) error {
	return r.db.WithContext(ctx).
		Model(&model.ContextBlock{}).
		Where("user_id = ? AND block_id = ?", userID, blockID).
		Updates(map[string]interface{}{"state": state, "summary": summary}).Error
}

func (r *contextBlockRepository) GetBlock(ctx context.Context, userID uint, blockID int) (*model.ContextBlock, error) {
	var b model.ContextBlock
	err := r.db.WithContext(ctx).
		Where("user_id = ? AND block_id = ?", userID, blockID).
		First(&b).Error
	if err != nil {
		return nil, err
	}
	return &b, nil
}

func (r *contextBlockRepository) ListActiveByUser(ctx context.Context, userID uint) ([]model.ContextBlock, error) {
	var blocks []model.ContextBlock
	err := r.db.WithContext(ctx).
		Where("user_id = ? AND state = ?", userID, model.BlockStateActive).
		Order("block_id ASC").
		Find(&blocks).Error
	return blocks, err
}

func (r *contextBlockRepository) SaveView(ctx context.Context, userID uint, view []model.ViewBlock) error {
	data, err := json.Marshal(view)
	if err != nil {
		return err
	}
	key := fmt.Sprintf("%s%d", viewKeyPrefix, userID)
	return r.redis.Set(ctx, key, data, viewTTL).Err()
}

func (r *contextBlockRepository) LoadView(ctx context.Context, userID uint) ([]model.ViewBlock, error) {
	key := fmt.Sprintf("%s%d", viewKeyPrefix, userID)
	data, err := r.redis.Get(ctx, key).Bytes()
	if err == redis.Nil {
		return []model.ViewBlock{}, nil
	}
	if err != nil {
		return nil, err
	}
	var view []model.ViewBlock
	if err := json.Unmarshal(data, &view); err != nil {
		return nil, err
	}
	return view, nil
}
