package service

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"pai-smart-go/internal/agent/tools/generated"
	"pai-smart-go/internal/model"
	"pai-smart-go/pkg/llm"
	"pai-smart-go/pkg/log"

	"github.com/gorilla/websocket"
)

const (
	generatedSkillDir       = "internal/agent/skills/generated"
	generatedSkillIndexFile = "internal/agent/skills/generated/SKILLS_INDEX.md"
)

type skillToolRequirement struct {
	Name                  string `json:"name"`
	Description           string `json:"description"`
	GenerationRequirement string `json:"generation_requirement"`
	Optional              bool   `json:"optional"`
}

type generatedSkillPayload struct {
	Name          string                 `json:"name"`
	Description   string                 `json:"description"`
	WorkflowPrompt string                `json:"workflow_prompt"`
	RequiredTools []skillToolRequirement `json:"required_tools"`
}

type savedSkillManifest struct {
	Name           string                 `json:"name"`
	Description    string                 `json:"description"`
	WorkflowPrompt string                 `json:"workflow_prompt"`
	RequiredTools  []skillToolRequirement `json:"required_tools"`
	Version        int                    `json:"version"`
	CreatedByUserID uint                  `json:"created_by_user_id"`
	Status         string                 `json:"status"`
	CreatedAt      string                 `json:"created_at"`
	UpdatedAt      string                 `json:"updated_at"`
}

func (s *chatService) tryHandleSkillGeneration(ctx context.Context, query string, user *model.User, _ []model.ChatMessage, writer *wsWriterInterceptor) (bool, error) {
	if !isSkillGenerationIntent(query) {
		return false, nil
	}

	if user.Role != "ADMIN" {
		_ = writer.WriteMessage(websocket.TextMessage, []byte("抱歉，Skill 自动生成功能目前仅对管理员开放。"))
		sendCompletion(writer.conn)
		return true, nil
	}

	if err := validateRequirement(query); err != nil {
		_ = writer.WriteMessage(websocket.TextMessage, []byte(fmt.Sprintf("抱歉，您的 skill 需求包含不安全描述或超出范围: %v", err)))
		sendCompletion(writer.conn)
		return true, nil
	}

	result, err := s.generateSkillFromRequest(ctx, user.ID, query)
	if err != nil {
		msg := fmt.Sprintf("skill 生成失败: %v", err)
		_ = writer.WriteMessage(websocket.TextMessage, []byte(msg))
		sendCompletion(writer.conn)
		_ = s.addMessageToConversation(context.Background(), user.ID, query, msg)
		return true, nil
	}

	answer := fmt.Sprintf("已创建 skill。\n- skill: %s\n- 文件: %s\n- 复用工具: %s\n- 新建工具: %s\n- 调用方式: 使用 skill %s <你的任务>",
		result.Manifest.Name,
		result.FilePath,
		strings.Join(result.ReusedTools, ", "),
		strings.Join(result.CreatedTools, ", "),
		result.Manifest.Name,
	)
	_ = writer.WriteMessage(websocket.TextMessage, []byte(answer))
	sendCompletion(writer.conn)
	_ = s.addMessageToConversation(context.Background(), user.ID, query, answer)
	return true, nil
}

type generatedSkillResult struct {
	Manifest     savedSkillManifest
	FilePath     string
	CreatedTools []string
	ReusedTools  []string
}

func (s *chatService) generateSkillFromRequest(ctx context.Context, userID uint, requirement string) (*generatedSkillResult, error) {
	payload, err := generateSkillPayload(ctx, s.llmClient, requirement)
	if err != nil {
		return nil, err
	}
	if err := validateSkillPayload(payload); err != nil {
		return nil, err
	}

	existing := existingToolNameSet(ctx)
	createdTools := make([]string, 0)
	reusedTools := make([]string, 0)

	for _, req := range payload.RequiredTools {
		toolName := sanitizeToolName(req.Name)
		if toolName == "" {
			return nil, fmt.Errorf("required_tools 中存在非法 name")
		}
		if _, ok := existing[toolName]; ok {
			reusedTools = append(reusedTools, toolName)
			continue
		}
		if strings.TrimSpace(req.GenerationRequirement) == "" {
			if req.Optional {
				continue
			}
			return nil, fmt.Errorf("工具 %s 不存在且未提供 generation_requirement", toolName)
		}
		genRes, genErr := s.generateToolFileFromRequest(ctx, req.GenerationRequirement)
		if genErr != nil {
			if req.Optional {
				continue
			}
			return nil, fmt.Errorf("工具 %s 自动创建失败: %w", toolName, genErr)
		}
		createdTools = append(createdTools, genRes.ToolName)
		existing[genRes.ToolName] = struct{}{}
	}

	now := time.Now().Format(time.RFC3339)
	manifest := savedSkillManifest{
		Name:            sanitizeToolName(payload.Name),
		Description:     strings.TrimSpace(payload.Description),
		WorkflowPrompt:  strings.TrimSpace(payload.WorkflowPrompt),
		RequiredTools:   payload.RequiredTools,
		Version:         1,
		CreatedByUserID: userID,
		Status:          "active",
		CreatedAt:       now,
		UpdatedAt:       now,
	}

	if manifest.Name == "" {
		manifest.Name = fmt.Sprintf("generated_skill_%d", time.Now().Unix())
	}
	if manifest.Description == "" {
		manifest.Description = "自动生成 skill"
	}

	if err := os.MkdirAll(generatedSkillDir, 0o755); err != nil {
		return nil, fmt.Errorf("创建 skill 目录失败: %w", err)
	}

	filePath := filepath.Join(generatedSkillDir, manifest.Name+".json")
	b, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("skill 序列化失败: %w", err)
	}
	if err := os.WriteFile(filePath, append(b, '\n'), 0o644); err != nil {
		return nil, fmt.Errorf("skill 落盘失败: %w", err)
	}

	if err := appendGeneratedSkillIndex(manifest.Name, filePath, requirement, createdTools, reusedTools); err != nil {
		log.Warnf("append generated skill index failed: %v", err)
	}

	return &generatedSkillResult{
		Manifest:     manifest,
		FilePath:     filePath,
		CreatedTools: createdTools,
		ReusedTools:  reusedTools,
	}, nil
}

func generateSkillPayload(ctx context.Context, llmClient llm.Client, requirement string) (*generatedSkillPayload, error) {
	systemPrompt := `你是一个 Skill 设计器。根据用户需求生成 JSON，不要输出任何 JSON 之外内容。JSON 结构必须是：
{
  "name": "snake_case_skill_name",
  "description": "简短描述",
  "workflow_prompt": "执行该 skill 时要注入给模型的系统提示词",
  "required_tools": [
    {
      "name": "tool_name",
      "description": "工具用途",
      "generation_requirement": "当工具不存在时，用于自动生成该工具的需求描述",
      "optional": false
    }
  ]
}
要求：
1) name 只能小写字母数字下划线。
2) required_tools 可以为空数组。
3) 如果不需要工具，required_tools 返回 []。`

	raw, err := llmClient.GenerateOneShot(ctx, []llm.Message{{Role: "system", Content: systemPrompt}, {Role: "user", Content: requirement}})
	if err != nil {
		return nil, fmt.Errorf("llm skill 生成失败: %w", err)
	}
	jsonText, err := extractFirstJSONObject(raw)
	if err != nil {
		return nil, fmt.Errorf("skill 结果解析失败: %w", err)
	}
	var payload generatedSkillPayload
	if err := json.Unmarshal([]byte(jsonText), &payload); err != nil {
		return nil, fmt.Errorf("skill 反序列化失败: %w", err)
	}
	return &payload, nil
}

func validateSkillPayload(payload *generatedSkillPayload) error {
	if payload == nil {
		return fmt.Errorf("skill payload 为空")
	}
	payload.Name = sanitizeToolName(payload.Name)
	if payload.Name == "" {
		return fmt.Errorf("skill name 不能为空")
	}
	if len(payload.Name) > 80 {
		return fmt.Errorf("skill name 过长")
	}
	if strings.TrimSpace(payload.WorkflowPrompt) == "" {
		return fmt.Errorf("workflow_prompt 不能为空")
	}
	if len(payload.WorkflowPrompt) > 6000 {
		return fmt.Errorf("workflow_prompt 过长")
	}
	for i := range payload.RequiredTools {
		payload.RequiredTools[i].Name = sanitizeToolName(payload.RequiredTools[i].Name)
		if payload.RequiredTools[i].Name == "" {
			return fmt.Errorf("required_tools[%d].name 非法", i)
		}
		if len(payload.RequiredTools[i].GenerationRequirement) > 1200 {
			return fmt.Errorf("required_tools[%d].generation_requirement 过长", i)
		}
		if payload.RequiredTools[i].GenerationRequirement != "" {
			if err := validateRequirement(payload.RequiredTools[i].GenerationRequirement); err != nil {
				return fmt.Errorf("required_tools[%d] 校验失败: %w", i, err)
			}
		}
	}
	return nil
}

func isSkillGenerationIntent(query string) bool {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return false
	}
	keywords := []string{"生成skill", "创建skill", "新建skill", "做一个skill", "build skill", "create skill", "generate skill", "创建一个技能", "生成一个技能", "skill模板"}
	for _, k := range keywords {
		if strings.Contains(q, k) {
			return true
		}
	}
	return false
}

func resolveSkillCommand(query string) (string, string, bool) {
	trimmed := strings.TrimSpace(query)
	patterns := []*regexp.Regexp{
		regexp.MustCompile(`(?i)^使用\s+skill\s+([a-zA-Z0-9_\-]+)\s*(.*)$`),
		regexp.MustCompile(`(?i)^run\s+skill\s+([a-zA-Z0-9_\-]+)\s*(.*)$`),
		regexp.MustCompile(`(?i)^use\s+skill\s+([a-zA-Z0-9_\-]+)\s*(.*)$`),
	}
	for _, p := range patterns {
		m := p.FindStringSubmatch(trimmed)
		if len(m) == 3 {
			return sanitizeToolName(m[1]), strings.TrimSpace(m[2]), true
		}
	}
	return "", "", false
}

func (s *chatService) resolveSkillInvocation(query string) string {
	skillName, task, ok := resolveSkillCommand(query)
	if !ok || skillName == "" {
		return query
	}
	manifest, err := loadSkillManifest(skillName)
	if err != nil || manifest.Status != "active" {
		return query
	}
	if task == "" {
		task = "请执行该 skill 的默认任务。"
	}
	return fmt.Sprintf("%s\n\n用户任务：%s", manifest.WorkflowPrompt, task)
}

func loadSkillManifest(skillName string) (*savedSkillManifest, error) {
	path := filepath.Join(generatedSkillDir, sanitizeToolName(skillName)+".json")
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var manifest savedSkillManifest
	if err := json.Unmarshal(b, &manifest); err != nil {
		return nil, err
	}
	return &manifest, nil
}

func existingToolNameSet(ctx context.Context) map[string]struct{} {
	set := map[string]struct{}{
		"search_knowledge_base": {},
		"get_weather":           {},
		"web_search":            {},
		"create_custom_tool":    {},
	}
	for _, t := range generated.GetGeneratedTools() {
		info, err := t.Info(ctx)
		if err != nil {
			continue
		}
		name := sanitizeToolName(info.Name)
		if name != "" {
			set[name] = struct{}{}
		}
	}
	return set
}

func appendGeneratedSkillIndex(skillName string, filePath string, requirement string, createdTools []string, reusedTools []string) error {
	if err := os.MkdirAll(filepath.Dir(generatedSkillIndexFile), 0o755); err != nil {
		return err
	}
	if _, err := os.Stat(generatedSkillIndexFile); os.IsNotExist(err) {
		header := "# Generated Skills\n\nThis file is auto-maintained by chat skill codegen flow.\n\n"
		if err := os.WriteFile(generatedSkillIndexFile, []byte(header), 0o644); err != nil {
			return err
		}
	}
	req := strings.ReplaceAll(strings.TrimSpace(requirement), "\n", " ")
	if len(req) > 120 {
		req = req[:120] + "..."
	}
	line := fmt.Sprintf("- %s | `%s` | `%s` | created_tools=%s | reused_tools=%s | %s\n",
		time.Now().Format("2006-01-02 15:04:05"),
		skillName,
		filepath.ToSlash(filePath),
		strings.Join(createdTools, ","),
		strings.Join(reusedTools, ","),
		req,
	)
	f, err := os.OpenFile(generatedSkillIndexFile, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.WriteString(line)
	return err
}

// listSavedSkills 扫描 skill 目录，返回所有 active skill 的 DTO 列表。
func listSavedSkills() ([]model.SkillDTO, error) {
	entries, err := os.ReadDir(generatedSkillDir)
	if err != nil {
		if os.IsNotExist(err) {
			return []model.SkillDTO{}, nil
		}
		return nil, err
	}
	var results []model.SkillDTO
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".json" {
			continue
		}
		b, err := os.ReadFile(filepath.Join(generatedSkillDir, e.Name()))
		if err != nil {
			continue
		}
		var m savedSkillManifest
		if err := json.Unmarshal(b, &m); err != nil {
			continue
		}
		toolNames := make([]string, 0, len(m.RequiredTools))
		for _, t := range m.RequiredTools {
			toolNames = append(toolNames, t.Name)
		}
		results = append(results, model.SkillDTO{
			Name:           m.Name,
			Description:    m.Description,
			WorkflowPrompt: m.WorkflowPrompt,
			RequiredTools:  toolNames,
			Status:         m.Status,
			CreatedAt:      m.CreatedAt,
			InvokeHint:     "使用 skill " + m.Name + " <你的任务>",
		})
	}
	return results, nil
}
