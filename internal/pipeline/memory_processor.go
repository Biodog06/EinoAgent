package pipeline

import (
	"context"
	"fmt"
	"pai-smart-go/internal/service"
	"pai-smart-go/pkg/tasks"
)

// MemoryProcessor 是 Kafka memory-generation topic 的消费分发器。
type MemoryProcessor struct {
	svc service.MemoryService
}

func NewMemoryProcessor(svc service.MemoryService) *MemoryProcessor {
	return &MemoryProcessor{svc: svc}
}

func (p *MemoryProcessor) Process(ctx context.Context, task tasks.MemoryTask) error {
	switch task.Type {
	case tasks.MemoryTaskTypeFull:
		return p.svc.GenerateFull(ctx, task.UserID, task.BatchID)
	case tasks.MemoryTaskTypeIncremental:
		return p.svc.GenerateIncremental(ctx, task.UserID, task.TurnFrom, task.TurnTo, task.BatchID)
	case tasks.MemoryTaskTypeAudit:
		return p.svc.AuditBatch(ctx, task.BatchID)
	default:
		return fmt.Errorf("unknown memory task type: %s", task.Type)
	}
}
