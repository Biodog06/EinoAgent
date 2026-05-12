package service

import (
	"context"
	"pai-smart-go/internal/config"
	"pai-smart-go/internal/repository"
	"pai-smart-go/pkg/log"
	"pai-smart-go/pkg/tasks"
	"time"

	"github.com/google/uuid"
)

// MemoryTrigger 是周期性扫描 user_memory_state 并发任务的轻量后台 goroutine。
type MemoryTrigger struct {
	cfg          config.MemoryConfig
	memoryRepo   repository.UserMemoryRepository
	conversation repository.ConversationMessageRepository
	interval     time.Duration
}

func NewMemoryTrigger(cfg config.MemoryConfig, memRepo repository.UserMemoryRepository, conv repository.ConversationMessageRepository) *MemoryTrigger {
	interval := time.Duration(cfg.TriggerIntervalSec) * time.Second
	if interval <= 0 {
		interval = 30 * time.Second
	}
	return &MemoryTrigger{cfg: cfg, memoryRepo: memRepo, conversation: conv, interval: interval}
}

func (t *MemoryTrigger) Start(ctx context.Context) {
	if !t.cfg.Enabled {
		log.Info("Memory trigger disabled by config")
		return
	}
	log.Infof("Memory trigger started, interval=%s", t.interval)
	ticker := time.NewTicker(t.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			log.Info("Memory trigger stopped")
			return
		case <-ticker.C:
			t.scan(ctx)
		}
	}
}

func (t *MemoryTrigger) scan(ctx context.Context) {
	now := time.Now()
	idleBefore := now.Add(-time.Duration(t.cfg.IdleTimeoutMinutes) * time.Minute)
	incrBefore := now.AddDate(0, 0, -t.cfg.IncrementalDays)
	rows, err := t.memoryRepo.ListEligibleForTrigger(ctx, idleBefore, t.cfg.FullMinTurns, t.cfg.IncrementalTurns, incrBefore)
	if err != nil {
		log.Errorf("memory trigger scan failed: %v", err)
		return
	}
	for _, st := range rows {
		batchID := uuid.NewString()
		ok, err := t.memoryRepo.AcquirePendingLock(ctx, st.UserID, batchID)
		if err != nil || !ok {
			continue
		}
		if st.FullDone == 0 {
			err = produceMemoryTask(tasks.MemoryTask{
				Type:    tasks.MemoryTaskTypeFull,
				UserID:  st.UserID,
				BatchID: batchID,
			})
		} else {
			maxTurn, _ := t.conversation.GetMaxTurnIndex(ctx, st.UserID)
			fromTurn := maxTurn - st.TurnCount + 1
			if fromTurn < 0 {
				fromTurn = 0
			}
			err = produceMemoryTask(tasks.MemoryTask{
				Type:     tasks.MemoryTaskTypeIncremental,
				UserID:   st.UserID,
				TurnFrom: fromTurn,
				TurnTo:   maxTurn,
				BatchID:  batchID,
			})
		}
		if err != nil {
			log.Errorf("produce memory task failed: %v", err)
			_ = t.memoryRepo.ReleasePendingLock(ctx, st.UserID, batchID)
		}
	}
}
