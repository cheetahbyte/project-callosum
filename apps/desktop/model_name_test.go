package main

import "testing"

func TestModelNames(t *testing.T) {
	for id, want := range map[string]string{"gpt-6-sol": "GPT-6 Sol", "gpt-5.6-luna": "GPT-5.6 Luna", "claude-opus-5-6": "Claude Opus 5.6", "claude-sonnet-5-5": "Claude Sonnet 5.5", "deepseek-v4-flash-0731": "DeepSeek V4 Flash 0731", "unlimited-ocr-2": "Unlimited OCR 2", "team/My-Custom-ID": "team/My-Custom-ID"} {
		if got := modelName(id); got != want {
			t.Errorf("%s: got %q, want %q", id, got, want)
		}
	}
}
