package kafka

import (
	"context"
	"encoding/json"
	"fmt"
	"pai-smart-go/internal/config"
	"pai-smart-go/pkg/database"
	"pai-smart-go/pkg/log"
	"pai-smart-go/pkg/tasks"
	"time"

	"github.com/segmentio/kafka-go"
)

// MemoryTaskProcessor 处理 MemoryTask 的接口。
type MemoryTaskProcessor interface {
	Process(ctx context.Context, task tasks.MemoryTask) error
}

var memoryProducer *kafka.Writer

// InitMemoryProducer 初始化 memory 任务专用 Kafka 生产者。
func InitMemoryProducer(cfg config.KafkaConfig, topic string) {
	memoryProducer = &kafka.Writer{
		Addr:     kafka.TCP(cfg.Brokers),
		Topic:    topic,
		Balancer: &kafka.LeastBytes{},
	}
	log.Infof("Memory Kafka 生产者初始化成功 (topic=%s)", topic)
}

// ProduceMemoryTask 发送一个 MemoryTask 到 Kafka。
func ProduceMemoryTask(task tasks.MemoryTask) error {
	if memoryProducer == nil {
		return fmt.Errorf("memory producer not initialized")
	}
	taskBytes, err := json.Marshal(task)
	if err != nil {
		return err
	}
	return memoryProducer.WriteMessages(context.Background(), kafka.Message{Value: taskBytes})
}

// StartMemoryConsumer 启动 memory 任务消费者，结构与 file-processing 一致。
func StartMemoryConsumer(cfg config.KafkaConfig, topic string, processor MemoryTaskProcessor) {
	r := kafka.NewReader(kafka.ReaderConfig{
		Brokers:  []string{cfg.Brokers},
		Topic:    topic,
		GroupID:  "pai-smart-memory-consumer",
		MinBytes: 1,
		MaxBytes: 10e6,
	})
	log.Infof("Memory Kafka 消费者已启动，监听主题 '%s'", topic)

	for {
		m, err := r.FetchMessage(context.Background())
		if err != nil {
			log.Error("从 Memory Kafka 读取消息失败", err)
			break
		}

		var task tasks.MemoryTask
		if err := json.Unmarshal(m.Value, &task); err != nil {
			log.Errorf("解析 MemoryTask 失败: %v, value=%s", err, string(m.Value))
			_ = r.CommitMessages(context.Background(), m)
			continue
		}

		log.Infof("处理 MemoryTask: type=%s, user=%d, batch=%s", task.Type, task.UserID, task.BatchID)
		if err := processor.Process(context.Background(), task); err != nil {
			log.Errorf("MemoryTask 处理失败: batch=%s, err=%v", task.BatchID, err)
			attemptsKey := fmt.Sprintf("kafka:memory:attempts:%s", task.BatchID)
			attempts, incErr := database.RDB.Incr(context.Background(), attemptsKey).Result()
			if incErr == nil {
				_ = database.RDB.Expire(context.Background(), attemptsKey, 24*time.Hour).Err()
			}
			if incErr != nil {
				continue
			}
			if attempts >= 3 {
				log.Errorf("MemoryTask 多次失败，放弃 (batch=%s)", task.BatchID)
				if err := r.CommitMessages(context.Background(), m); err != nil {
					log.Errorf("提交 memory offset 失败: %v", err)
				}
			}
		} else {
			_ = database.RDB.Del(context.Background(), fmt.Sprintf("kafka:memory:attempts:%s", task.BatchID)).Err()
			if err := r.CommitMessages(context.Background(), m); err != nil {
				log.Errorf("提交 memory offset 失败: %v", err)
			}
		}
	}

	if err := r.Close(); err != nil {
		log.Fatalf("关闭 memory 消费者失败: %v", err)
	}
}
