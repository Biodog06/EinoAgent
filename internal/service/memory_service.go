package service

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"pai-smart-go/internal/config"
	"pai-smart-go/internal/model"
	"pai-smart-go/internal/repository"
	"pai-smart-go/pkg/embedding"
	"pai-smart-go/pkg/es"
	"pai-smart-go/pkg/llm"
	"pai-smart-go/pkg/log"
	"pai-smart-go/pkg/tasks"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/go-redis/redis/v8"
	"github.com/google/uuid"
)

// MemoryService 暴露记忆生成/检索/审计能力。
type MemoryService interface {
	GenerateFull(ctx context.Context, userID uint, batchID string) error
	GenerateIncremental(ctx context.Context, userID uint, fromTurn, toTurn int, batchID string) error
	AuditBatch(ctx context.Context, batchID string) error
	RetrieveRelevant(ctx context.Context, userID uint, query string, topK int) ([]string, error)

	OnTurnAppended(ctx context.Context, userID uint) error
}

type memoryService struct {
	cfg          config.MemoryConfig
	conversation repository.ConversationMessageRepository
	memoryRepo   repository.UserMemoryRepository
	embedder     embedding.Client
	fullLLM      llm.Client
	incrLLM      llm.Client
	auditLLM     llm.Client
	redis        *redis.Client
}

func NewMemoryService(
	cfg config.MemoryConfig,
	conversation repository.ConversationMessageRepository,
	memoryRepo repository.UserMemoryRepository,
	embedder embedding.Client,
	fullLLM, incrLLM, auditLLM llm.Client,
	redisClient *redis.Client,
) MemoryService {
	return &memoryService{
		cfg:          cfg,
		conversation: conversation,
		memoryRepo:   memoryRepo,
		embedder:     embedder,
		fullLLM:      fullLLM,
		incrLLM:      incrLLM,
		auditLLM:     auditLLM,
		redis:        redisClient,
	}
}

// ============== 触发埋点 ==============

func (s *memoryService) OnTurnAppended(ctx context.Context, userID uint) error {
	if !s.cfg.Enabled {
		return nil
	}
	now := time.Now()
	if err := s.memoryRepo.IncrementTurnCount(ctx, userID, now); err != nil {
		return err
	}
	state, err := s.memoryRepo.GetState(ctx, userID)
	if err != nil || state == nil {
		return err
	}
	if state.PendingTaskBatchID != "" {
		return nil
	}
	// 兜底硬阈值：不等 ticker
	if state.FullDone == 0 && state.TurnCount >= s.cfg.FullForceTurns {
		s.scheduleFull(ctx, userID)
	} else if state.FullDone == 1 && state.TurnCount >= s.cfg.IncrementalTurns {
		s.scheduleIncremental(ctx, userID, state)
	}
	return nil
}

func (s *memoryService) scheduleFull(ctx context.Context, userID uint) {
	batchID := uuid.NewString()
	ok, err := s.memoryRepo.AcquirePendingLock(ctx, userID, batchID)
	if err != nil || !ok {
		return
	}
	if err := produceMemoryTask(tasks.MemoryTask{
		Type:    tasks.MemoryTaskTypeFull,
		UserID:  userID,
		BatchID: batchID,
	}); err != nil {
		log.Errorf("produce full memory task failed: %v", err)
		_ = s.memoryRepo.ReleasePendingLock(ctx, userID, batchID)
	}
}

func (s *memoryService) scheduleIncremental(ctx context.Context, userID uint, state *model.UserMemoryState) {
	batchID := uuid.NewString()
	ok, err := s.memoryRepo.AcquirePendingLock(ctx, userID, batchID)
	if err != nil || !ok {
		return
	}
	maxTurn, _ := s.conversation.GetMaxTurnIndex(ctx, userID)
	fromTurn := maxTurn - state.TurnCount + 1
	if fromTurn < 0 {
		fromTurn = 0
	}
	if err := produceMemoryTask(tasks.MemoryTask{
		Type:     tasks.MemoryTaskTypeIncremental,
		UserID:   userID,
		TurnFrom: fromTurn,
		TurnTo:   maxTurn,
		BatchID:  batchID,
	}); err != nil {
		log.Errorf("produce incremental memory task failed: %v", err)
		_ = s.memoryRepo.ReleasePendingLock(ctx, userID, batchID)
	}
}

// produceMemoryTask 是一个变量以便测试 mock。
var produceMemoryTask = func(t tasks.MemoryTask) error {
	return defaultProduceMemoryTask(t)
}

// ============== 全量生成 ==============

const piiPromptHeader = `禁止在输出中包含：密码、token、API key、手机号、身份证号、银行卡号、邮箱、家庭住址。
若用户消息出现上述内容，对应记忆条目必须省略或脱敏。`

const fullSchemaPrompt = `请输出严格的 JSON，格式：
[{"category":"profile|preference|fact|feedback","content":"...","confidence":0.0~1.0}]
不要包含任何额外说明文字。`

func (s *memoryService) GenerateFull(ctx context.Context, userID uint, batchID string) error {
	defer s.releaseLock(ctx, userID, batchID)

	msgs, err := s.conversation.LoadAllByUser(ctx, userID)
	if err != nil {
		return fmt.Errorf("load conversation: %w", err)
	}
	if len(msgs) == 0 {
		log.Warnf("[Memory] user %d has no conversation, skip full", userID)
		return s.markFullDone(ctx, userID)
	}

	prompt := buildFullPrompt(msgs)
	resp, err := s.fullLLM.GenerateOneShot(ctx, []llm.Message{{Role: "user", Content: prompt}})
	if err != nil {
		return fmt.Errorf("full llm call: %w", err)
	}
	items, err := parseMemoryItems(resp)
	if err != nil {
		return fmt.Errorf("parse full memory items: %w", err)
	}
	items = filterPII(items)
	if len(items) == 0 {
		return s.markFullDone(ctx, userID)
	}

	maxTurn, _ := s.conversation.GetMaxTurnIndex(ctx, userID)
	sourceRange := fmt.Sprintf("turn:0-%d", maxTurn)
	memories := make([]*model.UserMemory, 0, len(items))
	for _, it := range items {
		memories = append(memories, &model.UserMemory{
			UserID:      userID,
			Category:    it.Category,
			Content:     it.Content,
			SourceRange: sourceRange,
			Confidence:  it.Confidence,
			Audited:     model.MemoryAuditPending,
			Version:     1,
		})
	}
	if err := s.memoryRepo.BatchInsert(ctx, memories); err != nil {
		return fmt.Errorf("batch insert memory: %w", err)
	}
	for _, m := range memories {
		if err := s.indexMemoryDoc(ctx, m); err != nil {
			log.Errorf("index user_memory failed (id=%d): %v", m.ID, err)
		}
	}
	return s.markFullDone(ctx, userID)
}

func (s *memoryService) markFullDone(ctx context.Context, userID uint) error {
	now := time.Now()
	state, _ := s.memoryRepo.GetState(ctx, userID)
	if state == nil {
		state = &model.UserMemoryState{UserID: userID}
	}
	state.FullDone = 1
	state.LastFullAt = &now
	state.TurnCount = 0
	state.PendingTaskBatchID = ""
	return s.memoryRepo.UpsertState(ctx, state)
}

// ============== 增量生成 ==============

const incrSchemaPrompt = `请输出严格的 JSON，格式：
{"add":[{"category":"...","content":"...","confidence":0.0~1.0}],
 "update":[{"id":<existing_id>,"new_content":"..."}],
 "delete":[<existing_id>...]}
不要包含任何额外说明文字。`

func (s *memoryService) GenerateIncremental(ctx context.Context, userID uint, fromTurn, toTurn int, batchID string) error {
	defer s.releaseLock(ctx, userID, batchID)

	msgs, err := s.conversation.LoadRange(ctx, userID, fromTurn, toTurn)
	if err != nil {
		return fmt.Errorf("load range: %w", err)
	}
	existing, err := s.memoryRepo.ListByUser(ctx, userID)
	if err != nil {
		return fmt.Errorf("list existing memory: %w", err)
	}
	prompt := buildIncrementalPrompt(existing, msgs)

	resp, err := s.incrLLM.GenerateOneShot(ctx, []llm.Message{{Role: "user", Content: prompt}})
	patch, parseErr := parseMemoryPatch(resp)
	if err != nil || parseErr != nil {
		log.Warnf("[Memory] memory_incr_parse_fallback user=%d err=%v parseErr=%v", userID, err, parseErr)
		resp, err = s.fullLLM.GenerateOneShot(ctx, []llm.Message{{Role: "user", Content: prompt}})
		if err != nil {
			return fmt.Errorf("upgrade full llm call: %w", err)
		}
		patch, parseErr = parseMemoryPatch(resp)
		if parseErr != nil {
			return fmt.Errorf("parse incremental patch (after upgrade): %w", parseErr)
		}
	}
	patch.Add = filterPII(patch.Add)

	if err := s.applyPatch(ctx, userID, fromTurn, toTurn, patch, false); err != nil {
		return err
	}

	now := time.Now()
	state, _ := s.memoryRepo.GetState(ctx, userID)
	if state == nil {
		state = &model.UserMemoryState{UserID: userID}
	}
	state.LastIncrAt = &now
	state.TurnCount = 0
	state.PendingTaskBatchID = ""
	if err := s.memoryRepo.UpsertState(ctx, state); err != nil {
		return err
	}

	if rand.Float64() < s.cfg.AuditSampleRate {
		if err := s.stashAuditSnapshot(ctx, batchID, existing, msgs, patch); err != nil {
			log.Errorf("stash audit snapshot failed: %v", err)
		} else {
			_ = produceMemoryTask(tasks.MemoryTask{
				Type:    tasks.MemoryTaskTypeAudit,
				UserID:  userID,
				BatchID: batchID,
			})
		}
	}
	return nil
}

func (s *memoryService) applyPatch(ctx context.Context, userID uint, fromTurn, toTurn int, patch MemoryPatch, isAuditOverride bool) error {
	sourceRange := fmt.Sprintf("turn:%d-%d", fromTurn, toTurn)
	if len(patch.Add) > 0 {
		toInsert := make([]*model.UserMemory, 0, len(patch.Add))
		for _, it := range patch.Add {
			audited := model.MemoryAuditPending
			if isAuditOverride {
				audited = model.MemoryAuditRevised
			}
			toInsert = append(toInsert, &model.UserMemory{
				UserID:      userID,
				Category:    it.Category,
				Content:     it.Content,
				SourceRange: sourceRange,
				Confidence:  it.Confidence,
				Audited:     audited,
				Version:     1,
			})
		}
		if err := s.memoryRepo.BatchInsert(ctx, toInsert); err != nil {
			return fmt.Errorf("apply add: %w", err)
		}
		for _, m := range toInsert {
			if err := s.indexMemoryDoc(ctx, m); err != nil {
				log.Errorf("index user_memory (add) failed: %v", err)
			}
		}
	}
	for _, up := range patch.Update {
		if err := s.memoryRepo.UpdateContent(ctx, up.ID, up.NewContent); err != nil {
			log.Errorf("apply update id=%d failed: %v", up.ID, err)
			continue
		}
		updated, err := s.memoryRepo.GetByID(ctx, up.ID)
		if err == nil && updated != nil {
			if err := s.indexMemoryDoc(ctx, updated); err != nil {
				log.Errorf("reindex user_memory (update) failed: %v", err)
			}
		}
	}
	if len(patch.Delete) > 0 {
		if err := s.memoryRepo.DeleteByIDs(ctx, patch.Delete); err != nil {
			log.Errorf("apply delete failed: %v", err)
		}
		for _, id := range patch.Delete {
			_ = es.DeleteUserMemory(ctx, memoryDocID(id))
		}
	}
	return nil
}

// ============== 抽样审计 ==============

type auditSnapshot struct {
	UserID    uint                  `json:"user_id"`
	FromTurn  int                   `json:"from_turn"`
	ToTurn    int                   `json:"to_turn"`
	Existing  []model.UserMemory    `json:"existing"`
	NewMsgs   []model.ConversationMessage `json:"new_msgs"`
	Patch     MemoryPatch           `json:"patch"`
}

func (s *memoryService) stashAuditSnapshot(ctx context.Context, batchID string, existing []model.UserMemory, newMsgs []model.ConversationMessage, patch MemoryPatch) error {
	snap := auditSnapshot{
		Existing: existing,
		NewMsgs:  newMsgs,
		Patch:    patch,
	}
	body, err := json.Marshal(snap)
	if err != nil {
		return err
	}
	return s.redis.Set(ctx, auditKey(batchID), body, time.Hour).Err()
}

func (s *memoryService) AuditBatch(ctx context.Context, batchID string) error {
	body, err := s.redis.Get(ctx, auditKey(batchID)).Bytes()
	if err != nil {
		return fmt.Errorf("load audit snapshot: %w", err)
	}
	var snap auditSnapshot
	if err := json.Unmarshal(body, &snap); err != nil {
		return err
	}

	prompt := buildIncrementalPrompt(snap.Existing, snap.NewMsgs)
	resp, err := s.auditLLM.GenerateOneShot(ctx, []llm.Message{{Role: "user", Content: prompt}})
	if err != nil {
		return fmt.Errorf("audit llm call: %w", err)
	}
	supervisor, err := parseMemoryPatch(resp)
	if err != nil {
		return fmt.Errorf("parse supervisor patch: %w", err)
	}

	errorRate := compareErrorRate(snap.Patch, supervisor)
	log.Infof("[Memory] audit batch=%s errorRate=%.2f threshold=%.2f", batchID, errorRate, s.cfg.AuditErrorThreshold)
	if errorRate <= s.cfg.AuditErrorThreshold {
		// 标记 add 部分为 audited=approved
		ids := make([]uint64, 0)
		userMems, _ := s.memoryRepo.ListByUser(ctx, snap.UserID)
		for _, m := range userMems {
			if m.Audited == model.MemoryAuditPending {
				ids = append(ids, m.ID)
			}
		}
		if len(ids) > 0 {
			_ = s.memoryRepo.MarkAudited(ctx, ids, model.MemoryAuditApproved)
		}
		return nil
	}

	// 错误率超阈值：回滚原 patch、应用监督结果
	rollback := MemoryPatch{
		Delete: collectAddIDs(snap.UserID, snap.Patch.Add, s.memoryRepo, ctx),
	}
	if err := s.applyPatch(ctx, snap.UserID, snap.FromTurn, snap.ToTurn, rollback, false); err != nil {
		log.Errorf("rollback failed: %v", err)
	}
	if err := s.applyPatch(ctx, snap.UserID, snap.FromTurn, snap.ToTurn, supervisor, true); err != nil {
		return fmt.Errorf("apply supervisor patch: %w", err)
	}
	return nil
}

func collectAddIDs(userID uint, added []MemoryItem, repo repository.UserMemoryRepository, ctx context.Context) []uint64 {
	if len(added) == 0 {
		return nil
	}
	mems, err := repo.ListByUser(ctx, userID)
	if err != nil {
		return nil
	}
	addedSet := make(map[string]struct{}, len(added))
	for _, a := range added {
		addedSet[a.Category+"|"+a.Content] = struct{}{}
	}
	var ids []uint64
	for _, m := range mems {
		if _, ok := addedSet[m.Category+"|"+m.Content]; ok {
			ids = append(ids, m.ID)
		}
	}
	return ids
}

func compareErrorRate(small, supervisor MemoryPatch) float64 {
	supervisorCount := len(supervisor.Add) + len(supervisor.Update) + len(supervisor.Delete)
	if supervisorCount == 0 {
		return 0
	}
	supervisorAdd := make(map[string]struct{})
	for _, a := range supervisor.Add {
		supervisorAdd[a.Category+"|"+strings.TrimSpace(a.Content)] = struct{}{}
	}
	matched := 0
	for _, a := range small.Add {
		key := a.Category + "|" + strings.TrimSpace(a.Content)
		if _, ok := supervisorAdd[key]; ok {
			matched++
		}
	}
	supervisorDel := make(map[uint64]struct{})
	for _, id := range supervisor.Delete {
		supervisorDel[id] = struct{}{}
	}
	for _, id := range small.Delete {
		if _, ok := supervisorDel[id]; ok {
			matched++
		}
	}
	supervisorUpd := make(map[uint64]struct{})
	for _, u := range supervisor.Update {
		supervisorUpd[u.ID] = struct{}{}
	}
	for _, u := range small.Update {
		if _, ok := supervisorUpd[u.ID]; ok {
			matched++
		}
	}
	return 1.0 - float64(matched)/float64(supervisorCount)
}

// ============== 检索 ==============

func (s *memoryService) RetrieveRelevant(ctx context.Context, userID uint, query string, topK int) ([]string, error) {
	if !s.cfg.Enabled || topK <= 0 {
		return nil, nil
	}
	vec, err := s.embedder.CreateEmbedding(ctx, query)
	if err != nil {
		return nil, err
	}
	hits, err := es.SearchUserMemory(ctx, userID, vec, topK, s.cfg.RetrieveMinScore)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(hits))
	for _, h := range hits {
		out = append(out, h.Content)
	}
	return out, nil
}

// ============== 工具函数 ==============

func (s *memoryService) releaseLock(ctx context.Context, userID uint, batchID string) {
	if err := s.memoryRepo.ReleasePendingLock(ctx, userID, batchID); err != nil {
		log.Errorf("release pending lock failed: %v", err)
	}
}

func (s *memoryService) indexMemoryDoc(ctx context.Context, m *model.UserMemory) error {
	vec, err := s.embedder.CreateEmbedding(ctx, m.Content)
	if err != nil {
		return err
	}
	return es.IndexUserMemory(ctx, es.EsUserMemory{
		MemoryID: memoryDocID(m.ID),
		UserID:   m.UserID,
		Category: m.Category,
		Content:  m.Content,
		Vector:   vec,
		Version:  m.Version,
		Audited:  m.Audited,
	})
}

func memoryDocID(id uint64) string { return "mem-" + strconv.FormatUint(id, 10) }

func auditKey(batchID string) string { return "memory:audit:" + batchID }

// ============== Prompt 构造 / 解析 ==============

type MemoryItem struct {
	Category   string  `json:"category"`
	Content    string  `json:"content"`
	Confidence float32 `json:"confidence"`
}

type MemoryUpdate struct {
	ID         uint64 `json:"id"`
	NewContent string `json:"new_content"`
}

type MemoryPatch struct {
	Add    []MemoryItem   `json:"add"`
	Update []MemoryUpdate `json:"update"`
	Delete []uint64       `json:"delete"`
}

func buildFullPrompt(msgs []model.ConversationMessage) string {
	var sb strings.Builder
	sb.WriteString(piiPromptHeader)
	sb.WriteString("\n\n你是一个用户长期记忆抽取助手。请根据以下完整对话历史，抽取用户的稳定特征/偏好/事实/反馈，按 category 归类。\n")
	sb.WriteString(fullSchemaPrompt)
	sb.WriteString("\n\n对话历史：\n")
	for _, m := range msgs {
		sb.WriteString(fmt.Sprintf("[%d] %s: %s\n", m.TurnIndex, m.Role, m.Content))
	}
	return sb.String()
}

func buildIncrementalPrompt(existing []model.UserMemory, newMsgs []model.ConversationMessage) string {
	var sb strings.Builder
	sb.WriteString(piiPromptHeader)
	sb.WriteString("\n\n你是用户长期记忆维护助手。基于「已有记忆」和「新对话」，输出对记忆库的修改 patch（add/update/delete）。\n")
	sb.WriteString(incrSchemaPrompt)
	sb.WriteString("\n\n已有记忆：\n")
	if len(existing) == 0 {
		sb.WriteString("（空）\n")
	} else {
		for _, m := range existing {
			sb.WriteString(fmt.Sprintf("- id=%d category=%s content=%s\n", m.ID, m.Category, m.Content))
		}
	}
	sb.WriteString("\n新对话：\n")
	for _, m := range newMsgs {
		sb.WriteString(fmt.Sprintf("[%d] %s: %s\n", m.TurnIndex, m.Role, m.Content))
	}
	return sb.String()
}

func parseMemoryItems(resp string) ([]MemoryItem, error) {
	jsonStr := extractJSON(resp, '[', ']')
	if jsonStr == "" {
		return nil, fmt.Errorf("no json array in response")
	}
	var items []MemoryItem
	if err := json.Unmarshal([]byte(jsonStr), &items); err != nil {
		return nil, err
	}
	return items, nil
}

func parseMemoryPatch(resp string) (MemoryPatch, error) {
	jsonStr := extractJSON(resp, '{', '}')
	if jsonStr == "" {
		return MemoryPatch{}, fmt.Errorf("no json object in response")
	}
	var patch MemoryPatch
	if err := json.Unmarshal([]byte(jsonStr), &patch); err != nil {
		return MemoryPatch{}, err
	}
	return patch, nil
}

func extractJSON(s string, open, close byte) string {
	start := strings.IndexByte(s, open)
	end := strings.LastIndexByte(s, close)
	if start == -1 || end == -1 || end <= start {
		return ""
	}
	return s[start : end+1]
}

// PII 正则白名单丢弃策略
var (
	rePhone   = regexp.MustCompile(`\b\d{11}\b`)
	reIDCard  = regexp.MustCompile(`\b\d{17}[\dXx]\b`)
	reBank    = regexp.MustCompile(`\b\d{16,19}\b`)
	reEmail   = regexp.MustCompile(`[\w._%+-]+@[\w.-]+\.[a-zA-Z]{2,}`)
)

func filterPII(items []MemoryItem) []MemoryItem {
	out := make([]MemoryItem, 0, len(items))
	for _, it := range items {
		if containsPII(it.Content) {
			log.Warnf("[Memory] PII detected, drop item: category=%s", it.Category)
			continue
		}
		if it.Category == "" || it.Content == "" {
			continue
		}
		out = append(out, it)
	}
	return out
}

func containsPII(s string) bool {
	return rePhone.MatchString(s) || reIDCard.MatchString(s) || reBank.MatchString(s) || reEmail.MatchString(s)
}
