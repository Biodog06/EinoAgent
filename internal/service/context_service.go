package service

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"pai-smart-go/internal/config"
	"pai-smart-go/internal/model"
	"pai-smart-go/internal/repository"
	"pai-smart-go/pkg/llm"
	"pai-smart-go/pkg/log"

	"github.com/cloudwego/eino/schema"
)

// ToolResultInterceptor 是 graph 包使用的接口，避免包循环依赖。
type ToolResultInterceptor interface {
	InterceptToolResults(ctx context.Context, userID uint, msgs []*schema.Message) []*schema.Message
}

// ContextService 管理上下文视图的完整生命周期。
type ContextService interface {
	ToolResultInterceptor

	AppendBlock(ctx context.Context, userID uint, blockType, content, toolName string) (int, error)
	LoadView(ctx context.Context, userID uint) ([]model.ChatMessage, error)
	Compress(ctx context.Context, userID uint)
	RecoverBlock(ctx context.Context, userID uint, blockID int) (string, error)
	TotalTokens(view []model.ViewBlock) int
}

type contextService struct {
	cfg          config.ContextConfig
	repo         repository.ContextBlockRepository
	compressLLM  llm.Client
}

func NewContextService(cfg config.ContextConfig, repo repository.ContextBlockRepository, compressLLM llm.Client) ContextService {
	return &contextService{cfg: cfg, repo: repo, compressLLM: compressLLM}
}

// ============== AppendBlock ==============

func (s *contextService) AppendBlock(ctx context.Context, userID uint, blockType, content, toolName string) (int, error) {
	blockID, err := s.repo.NextBlockID(ctx, userID)
	if err != nil {
		return 0, fmt.Errorf("next block id: %w", err)
	}

	contentPath, err := s.writeDisk(userID, blockID, blockType, toolName, content)
	if err != nil {
		log.Errorf("[Context] write disk failed user=%d block=%d: %v", userID, blockID, err)
		contentPath = ""
	}

	tokens := estimateTokens(content)
	block := &model.ContextBlock{
		UserID:        userID,
		BlockID:       blockID,
		Type:          blockType,
		State:         model.BlockStateActive,
		TokenEstimate: tokens,
		ContentPath:   contentPath,
		ToolName:      toolName,
	}
	if err := s.repo.InsertBlock(ctx, block); err != nil {
		return 0, fmt.Errorf("insert block: %w", err)
	}

	view, err := s.repo.LoadView(ctx, userID)
	if err != nil {
		view = []model.ViewBlock{}
	}
	view = append(view, model.ViewBlock{
		BlockID: blockID,
		Type:    blockType,
		State:   model.BlockStateActive,
		Content: content,
		Ref:     fmt.Sprintf("#%d", blockID),
	})
	if err := s.repo.SaveView(ctx, userID, view); err != nil {
		log.Errorf("[Context] save view failed: %v", err)
	}
	return blockID, nil
}

// ============== InterceptToolResults ==============

func (s *contextService) InterceptToolResults(ctx context.Context, userID uint, msgs []*schema.Message) []*schema.Message {
	if !s.cfg.Enabled {
		return msgs
	}
	threshold := s.cfg.ToolResultDiskThresholdBytes
	if threshold <= 0 {
		threshold = 2048
	}
	out := make([]*schema.Message, 0, len(msgs))
	for _, m := range msgs {
		if m.Role != schema.Tool || len(m.Content) <= threshold {
			if m.Role == schema.Tool {
				toolName := ""
				if len(m.ToolCalls) > 0 {
					toolName = m.ToolCalls[0].Function.Name
				}
				s.AppendBlock(ctx, userID, model.BlockTypeToolResult, m.Content, toolName)
			}
			out = append(out, m)
			continue
		}

		// 超阈值：落盘 + 生成摘要 + 替换 content
		toolName := ""
		if len(m.ToolCalls) > 0 {
			toolName = m.ToolCalls[0].Function.Name
		}
		blockID, err := s.repo.NextBlockID(ctx, userID)
		if err != nil {
			log.Errorf("[Context] next block id for tool result: %v", err)
			out = append(out, m)
			continue
		}
		contentPath, _ := s.writeDisk(userID, blockID, model.BlockTypeToolResult, toolName, m.Content)
		summary := s.summarize(ctx, m.Content, "工具调用结果")
		tokens := estimateTokens(m.Content)
		block := &model.ContextBlock{
			UserID:        userID,
			BlockID:       blockID,
			Type:          model.BlockTypeToolResult,
			State:         model.BlockStateCompressed,
			TokenEstimate: tokens,
			ContentPath:   contentPath,
			Summary:       summary,
			ToolName:      toolName,
		}
		if err := s.repo.InsertBlock(ctx, block); err != nil {
			log.Errorf("[Context] insert tool block: %v", err)
		}

		view, _ := s.repo.LoadView(ctx, userID)
		view = append(view, model.ViewBlock{
			BlockID: blockID,
			Type:    model.BlockTypeToolResult,
			State:   model.BlockStateCompressed,
			Summary: summary,
			Ref:     fmt.Sprintf("#%d", blockID),
		})
		_ = s.repo.SaveView(ctx, userID, view)

		replaced := schema.ToolMessage(
			fmt.Sprintf("[上下文块 #%d 已落盘。摘要：%s]", blockID, summary),
			m.ToolCallID,
		)
		out = append(out, replaced)
	}
	return out
}

// ============== LoadView ==============

func (s *contextService) LoadView(ctx context.Context, userID uint) ([]model.ChatMessage, error) {
	if !s.cfg.Enabled {
		return nil, nil
	}
	view, err := s.repo.LoadView(ctx, userID)
	if err != nil {
		return nil, err
	}
	var msgs []model.ChatMessage
	for _, vb := range view {
		if vb.State == model.BlockStateDeleted {
			continue
		}
		var role, content string
		switch vb.Type {
		case model.BlockTypeUserMessage:
			role = "user"
		case model.BlockTypeAssistantMessage:
			role = "assistant"
		case model.BlockTypeToolResult:
			role = "tool"
		case model.BlockTypeToolCall:
			role = "assistant"
		default:
			role = "user"
		}
		if vb.State == model.BlockStateActive {
			content = vb.Content
		} else {
			content = fmt.Sprintf("[#%d 摘要: %s]", vb.BlockID, vb.Summary)
		}
		msgs = append(msgs, model.ChatMessage{
			Role:    role,
			Content: content,
		})
	}
	return msgs, nil
}

// ============== Compress ==============

func (s *contextService) Compress(ctx context.Context, userID uint) {
	if !s.cfg.Enabled {
		return
	}
	view, err := s.repo.LoadView(ctx, userID)
	if err != nil {
		log.Errorf("[Context] compress load view: %v", err)
		return
	}
	threshold := s.cfg.CompressThresholdTokens
	if threshold <= 0 {
		threshold = 6000
	}
	target := int(float64(threshold) * 0.8)
	keepTurns := s.cfg.KeepRecentTurns
	if keepTurns <= 0 {
		keepTurns = 10
	}

	total := s.TotalTokens(view)
	if total <= threshold {
		return
	}

	// 计算最近 keepTurns 轮的起始 block_id
	recentCutoff := recentCutoffBlockID(view, keepTurns)

	changed := false
	for i := range view {
		if total <= target {
			break
		}
		vb := &view[i]
		if vb.State != model.BlockStateActive {
			continue
		}
		tokens := estimateTokens(vb.Content)

		if vb.Type == model.BlockTypeToolResult {
			// tool result 直接压缩
			summary := vb.Summary
			if summary == "" {
				summary = s.summarize(ctx, vb.Content, "工具调用结果")
			}
			vb.State = model.BlockStateCompressed
			vb.Summary = summary
			vb.Content = ""
			_ = s.repo.UpdateBlockState(ctx, userID, vb.BlockID, model.BlockStateCompressed, summary)
			total -= tokens - estimateTokens(summary)
			changed = true
			continue
		}

		// 普通消息
		if vb.BlockID < recentCutoff && !containsKeyTerms(vb.Content) {
			vb.State = model.BlockStateDeleted
			vb.Content = ""
			_ = s.repo.UpdateBlockState(ctx, userID, vb.BlockID, model.BlockStateDeleted, "")
			total -= tokens
			changed = true
		} else {
			summary := s.summarize(ctx, vb.Content, "对话消息")
			vb.State = model.BlockStateCompressed
			vb.Summary = summary
			vb.Content = ""
			_ = s.repo.UpdateBlockState(ctx, userID, vb.BlockID, model.BlockStateCompressed, summary)
			total -= tokens - estimateTokens(summary)
			changed = true
		}
	}

	if changed {
		if err := s.repo.SaveView(ctx, userID, view); err != nil {
			log.Errorf("[Context] save compressed view: %v", err)
		}
	}
}

// ============== RecoverBlock ==============

func (s *contextService) RecoverBlock(ctx context.Context, userID uint, blockID int) (string, error) {
	block, err := s.repo.GetBlock(ctx, userID, blockID)
	if err != nil {
		return "", fmt.Errorf("get block metadata: %w", err)
	}
	if block.ContentPath == "" {
		return "", fmt.Errorf("block #%d has no disk content", blockID)
	}
	data, err := os.ReadFile(block.ContentPath)
	if err != nil {
		return "", fmt.Errorf("read disk file: %w", err)
	}
	var disk model.DiskBlock
	if err := json.Unmarshal(data, &disk); err != nil {
		return string(data), nil
	}
	return disk.Content, nil
}

// ============== TotalTokens ==============

func (s *contextService) TotalTokens(view []model.ViewBlock) int {
	total := 0
	for _, vb := range view {
		if vb.State == model.BlockStateDeleted {
			continue
		}
		if vb.State == model.BlockStateActive {
			total += estimateTokens(vb.Content)
		} else {
			total += estimateTokens(vb.Summary)
		}
	}
	return total
}

// ============== 工具函数 ==============

func (s *contextService) writeDisk(userID uint, blockID int, blockType, toolName, content string) (string, error) {
	dir := filepath.Join(s.cfg.DataDir, fmt.Sprintf("%d", userID))
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", err
	}
	path := filepath.Join(dir, fmt.Sprintf("%d.json", blockID))
	disk := model.DiskBlock{
		BlockID:   blockID,
		UserID:    userID,
		Type:      blockType,
		ToolName:  toolName,
		Content:   content,
		CreatedAt: time.Now(),
	}
	data, err := json.Marshal(disk)
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(path, data, 0644); err != nil {
		return "", err
	}
	return path, nil
}

func (s *contextService) summarize(ctx context.Context, content, hint string) string {
	if s.compressLLM == nil {
		if len(content) > 100 {
			return content[:100] + "…"
		}
		return content
	}
	prompt := fmt.Sprintf("请用一句话（不超过80字）概括以下%s的核心内容，不要添加任何解释：\n\n%s", hint, truncate(content, 3000))
	resp, err := s.compressLLM.GenerateOneShot(ctx, []llm.Message{{Role: "user", Content: prompt}})
	if err != nil {
		log.Warnf("[Context] summarize failed: %v", err)
		return truncate(content, 100)
	}
	return strings.TrimSpace(resp)
}

func estimateTokens(s string) int {
	if s == "" {
		return 0
	}
	runes := utf8.RuneCountInString(s)
	ascii := len(s)
	return runes/2 + (ascii-runes)/4
}

func truncate(s string, maxRunes int) string {
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes]) + "…"
}

func recentCutoffBlockID(view []model.ViewBlock, keepTurns int) int {
	// 找到倒数 keepTurns 个 user_message 的起始 block_id
	count := 0
	for i := len(view) - 1; i >= 0; i-- {
		if view[i].Type == model.BlockTypeUserMessage {
			count++
			if count >= keepTurns {
				return view[i].BlockID
			}
		}
	}
	return 0
}

var keyTerms = []string{"结论", "决策", "问题", "方案", "总结", "重要", "关键", "注意", "错误", "失败", "成功"}

func containsKeyTerms(s string) bool {
	lower := strings.ToLower(s)
	for _, t := range keyTerms {
		if strings.Contains(lower, t) {
			return true
		}
	}
	return false
}
