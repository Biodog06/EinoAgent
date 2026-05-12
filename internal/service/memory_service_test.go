package service

import (
	"pai-smart-go/pkg/log"
	"testing"
)

func TestMain(m *testing.M) {
	log.Init("info", "console", "")
	m.Run()
}

func TestExtractJSONArray(t *testing.T) {
	s := "模型说明...\n[{\"category\":\"fact\",\"content\":\"x\",\"confidence\":0.9}] 结束"
	got := extractJSON(s, '[', ']')
	want := `[{"category":"fact","content":"x","confidence":0.9}]`
	if got != want {
		t.Fatalf("extractJSON array: got %q want %q", got, want)
	}
}

func TestExtractJSONObject(t *testing.T) {
	s := "前言 {\"add\":[],\"update\":[],\"delete\":[]} 后话"
	got := extractJSON(s, '{', '}')
	want := `{"add":[],"update":[],"delete":[]}`
	if got != want {
		t.Fatalf("extractJSON object: got %q want %q", got, want)
	}
}

func TestParseMemoryItemsValid(t *testing.T) {
	resp := `[{"category":"profile","content":"用户是 Go 后端","confidence":0.9}]`
	items, err := parseMemoryItems(resp)
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if len(items) != 1 || items[0].Category != "profile" || items[0].Content != "用户是 Go 后端" {
		t.Fatalf("parsed wrong: %+v", items)
	}
}

func TestParseMemoryPatchValid(t *testing.T) {
	resp := `{"add":[{"category":"preference","content":"简短回答","confidence":0.8}],"update":[{"id":3,"new_content":"已更新"}],"delete":[7,8]}`
	patch, err := parseMemoryPatch(resp)
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if len(patch.Add) != 1 || patch.Update[0].ID != 3 || len(patch.Delete) != 2 {
		t.Fatalf("parsed wrong: %+v", patch)
	}
}

func TestFilterPIIDropsPhoneAndEmail(t *testing.T) {
	items := []MemoryItem{
		{Category: "fact", Content: "手机号 13912345678", Confidence: 1},
		{Category: "fact", Content: "普通事实", Confidence: 1},
		{Category: "fact", Content: "邮箱 user@example.com", Confidence: 1},
		{Category: "", Content: "缺少 category", Confidence: 1},
	}
	out := filterPII(items)
	if len(out) != 1 || out[0].Content != "普通事实" {
		t.Fatalf("filterPII wrong: %+v", out)
	}
}

func TestCompareErrorRate(t *testing.T) {
	small := MemoryPatch{
		Add:    []MemoryItem{{Category: "fact", Content: "A"}, {Category: "fact", Content: "B"}},
		Delete: []uint64{1},
	}
	supervisor := MemoryPatch{
		Add:    []MemoryItem{{Category: "fact", Content: "A"}, {Category: "fact", Content: "C"}},
		Delete: []uint64{1},
	}
	rate := compareErrorRate(small, supervisor)
	// supervisor total=3, matched: A(add) + 1(delete) = 2, errorRate = 1 - 2/3 ≈ 0.333
	if rate < 0.3 || rate > 0.4 {
		t.Fatalf("unexpected error rate: %v", rate)
	}
}

func TestMemoryDocIDFormat(t *testing.T) {
	if got := memoryDocID(42); got != "mem-42" {
		t.Fatalf("memoryDocID: %s", got)
	}
}
