package model

import (
	"slices"
	"testing"
)

// A key's list is cut to the models a chat can talk to: no speech,
// pictures, embeddings, dated snapshots of OpenAI's, nor its models that
// answer only through the Responses API.
func TestChatCapable(t *testing.T) {
	openai := chatCapable(OpenAI, []string{
		"gpt-5.2", "gpt-5.2-2026-10-01", "gpt-5.2-pro", "gpt-4o-mini-tts", "gpt-realtime", "o4-mini",
		"text-embedding-3-large", "dall-e-3", "whisper-1", "gpt-5-codex", "chatgpt-4o-latest", "gpt-image-1",
	})
	if want := []string{"o4-mini", "gpt-5.2", "chatgpt-4o-latest"}; !slices.Equal(openai, want) {
		t.Errorf("openai = %v, want %v", openai, want)
	}
	gemini := chatCapable(Gemini, []string{"gemini-3.8-flash", "gemini-3-pro", "gemini-2.5-flash-image", "gemini-embedding-001", "gemma-3-27b-it"})
	if want := []string{"gemini-3.8-flash", "gemini-3-pro"}; !slices.Equal(gemini, want) {
		t.Errorf("gemini = %v, want %v", gemini, want)
	}
	anthropic := chatCapable(Anthropic, []string{"claude-opus-5-5", "claude-haiku-5-5", "claude-opus-5-5"})
	if want := []string{"claude-opus-5-5", "claude-haiku-5-5"}; !slices.Equal(anthropic, want) {
		t.Errorf("anthropic = %v, want %v", anthropic, want)
	}
}
