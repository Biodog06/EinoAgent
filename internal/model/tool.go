package model

// ToolDTO 描述一个工具的信息。
type ToolDTO struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	IsGenerated bool   `json:"isGenerated"`
}

// SkillDTO 描述一个已生成 skill 的信息。
type SkillDTO struct {
	Name           string   `json:"name"`
	Description    string   `json:"description"`
	WorkflowPrompt string   `json:"workflowPrompt"`
	RequiredTools  []string `json:"requiredTools"`
	Status         string   `json:"status"`
	CreatedAt      string   `json:"createdAt"`
	InvokeHint     string   `json:"invokeHint"`
}
