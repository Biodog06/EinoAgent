package service

import "testing"

func TestResolveSkillCommand(t *testing.T) {
	tests := []struct {
		in        string
		wantSkill string
		wantTask  string
		wantOK    bool
	}{
		{"使用 skill report_assistant 生成周报", "report_assistant", "生成周报", true},
		{"use skill sec_reader summarize filing", "sec_reader", "summarize filing", true},
		{"run skill data_ops", "data_ops", "", true},
		{"普通聊天消息", "", "", false},
	}

	for _, tt := range tests {
		skill, task, ok := resolveSkillCommand(tt.in)
		if ok != tt.wantOK || skill != tt.wantSkill || task != tt.wantTask {
			t.Fatalf("resolveSkillCommand(%q) = (%q,%q,%v), want (%q,%q,%v)", tt.in, skill, task, ok, tt.wantSkill, tt.wantTask, tt.wantOK)
		}
	}
}

func TestValidateSkillPayload(t *testing.T) {
	good := &generatedSkillPayload{
		Name:           "report_assistant",
		Description:    "生成报告",
		WorkflowPrompt: "你是报告助手",
		RequiredTools: []skillToolRequirement{
			{Name: "web_search", Optional: true},
		},
	}
	if err := validateSkillPayload(good); err != nil {
		t.Fatalf("validateSkillPayload(good) err = %v", err)
	}

	bad := &generatedSkillPayload{Name: "", WorkflowPrompt: "x"}
	if err := validateSkillPayload(bad); err == nil {
		t.Fatalf("validateSkillPayload(bad) expected error")
	}
}
