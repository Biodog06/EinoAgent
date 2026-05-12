package tasks

const (
	MemoryTaskTypeFull        = "full"
	MemoryTaskTypeIncremental = "incremental"
	MemoryTaskTypeAudit       = "audit"
)

// MemoryTask 长期记忆生成/审计任务的 Kafka 消息体。
type MemoryTask struct {
	Type     string `json:"type"`
	UserID   uint   `json:"user_id"`
	TurnFrom int    `json:"turn_from"`
	TurnTo   int    `json:"turn_to"`
	BatchID  string `json:"batch_id"`
}
