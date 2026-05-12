package service

import (
	"pai-smart-go/pkg/kafka"
	"pai-smart-go/pkg/tasks"
)

func defaultProduceMemoryTask(t tasks.MemoryTask) error {
	return kafka.ProduceMemoryTask(t)
}
