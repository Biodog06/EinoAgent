package es

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"pai-smart-go/pkg/log"
	"strings"

	"github.com/elastic/go-elasticsearch/v8/esapi"
)

const UserMemoryIndex = "user_memory"

// EsUserMemory 是 user_memory 索引的文档结构。
type EsUserMemory struct {
	MemoryID string    `json:"memory_id"`
	UserID   uint      `json:"user_id"`
	Category string    `json:"category"`
	Content  string    `json:"content"`
	Vector   []float32 `json:"vector"`
	Version  int       `json:"version"`
	Audited  int8      `json:"audited"`
}

// CreateUserMemoryIndexIfNotExists 创建 user_memory 索引，dims 来自 embedding 配置。
func CreateUserMemoryIndexIfNotExists(dims int) error {
	res, err := ESClient.Indices.Exists([]string{UserMemoryIndex})
	if err != nil {
		return fmt.Errorf("check user_memory index: %w", err)
	}
	if !res.IsError() && res.StatusCode == http.StatusOK {
		log.Infof("索引 '%s' 已存在", UserMemoryIndex)
		return nil
	}
	if res.StatusCode != http.StatusNotFound {
		return fmt.Errorf("unexpected status when checking user_memory index: %d", res.StatusCode)
	}

	mapping := fmt.Sprintf(`{
        "mappings": {
            "properties": {
                "memory_id": { "type": "keyword" },
                "user_id":   { "type": "long" },
                "category":  { "type": "keyword" },
                "content": {
                    "type": "text",
                    "analyzer": "ik_max_word",
                    "search_analyzer": "ik_smart"
                },
                "vector": {
                    "type": "dense_vector",
                    "dims": %d,
                    "index": true,
                    "similarity": "cosine",
                    "index_options": {
                        "type": "hnsw",
                        "m": 24,
                        "ef_construction": 128
                    }
                },
                "version": { "type": "integer" },
                "audited": { "type": "byte" }
            }
        }
    }`, dims)

	createRes, err := ESClient.Indices.Create(
		UserMemoryIndex,
		ESClient.Indices.Create.WithBody(strings.NewReader(mapping)),
	)
	if err != nil {
		return fmt.Errorf("create user_memory index: %w", err)
	}
	if createRes.IsError() {
		return fmt.Errorf("create user_memory index returned error: %s", createRes.String())
	}
	log.Infof("索引 '%s' 创建成功 (dims=%d)", UserMemoryIndex, dims)
	return nil
}

// IndexUserMemory 写入或覆盖单条记忆。
func IndexUserMemory(ctx context.Context, doc EsUserMemory) error {
	body, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	req := esapi.IndexRequest{
		Index:      UserMemoryIndex,
		DocumentID: doc.MemoryID,
		Body:       bytes.NewReader(body),
		Refresh:    "true",
	}
	res, err := req.Do(ctx, ESClient)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.IsError() {
		return fmt.Errorf("index user memory failed: %s", res.String())
	}
	return nil
}

// DeleteUserMemory 删除单条记忆文档。
func DeleteUserMemory(ctx context.Context, memoryID string) error {
	req := esapi.DeleteRequest{
		Index:      UserMemoryIndex,
		DocumentID: memoryID,
		Refresh:    "true",
	}
	res, err := req.Do(ctx, ESClient)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.IsError() && res.StatusCode != http.StatusNotFound {
		return fmt.Errorf("delete user memory failed: %s", res.String())
	}
	return nil
}

// SearchUserMemory 在 user_memory 索引中按 knn + user_id filter 检索 TopK。
func SearchUserMemory(ctx context.Context, userID uint, vector []float32, topK int, minScore float32) ([]EsUserMemory, error) {
	body := map[string]interface{}{
		"knn": map[string]interface{}{
			"field":          "vector",
			"query_vector":   vector,
			"k":              topK,
			"num_candidates": topK * 4,
			"filter": map[string]interface{}{
				"term": map[string]interface{}{"user_id": userID},
			},
		},
		"_source": []string{"memory_id", "user_id", "category", "content", "version", "audited"},
		"size":    topK,
	}
	if minScore > 0 {
		body["min_score"] = minScore
	}
	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(body); err != nil {
		return nil, err
	}
	res, err := ESClient.Search(
		ESClient.Search.WithContext(ctx),
		ESClient.Search.WithIndex(UserMemoryIndex),
		ESClient.Search.WithBody(&buf),
	)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.IsError() {
		return nil, errors.New(res.String())
	}
	var parsed struct {
		Hits struct {
			Hits []struct {
				Source EsUserMemory `json:"_source"`
				Score  float64      `json:"_score"`
			} `json:"hits"`
		} `json:"hits"`
	}
	if err := json.NewDecoder(res.Body).Decode(&parsed); err != nil {
		return nil, err
	}
	out := make([]EsUserMemory, 0, len(parsed.Hits.Hits))
	for _, h := range parsed.Hits.Hits {
		out = append(out, h.Source)
	}
	return out, nil
}
