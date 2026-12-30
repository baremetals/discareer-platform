package domain

import (
	"errors"
	"testing"
)

func TestValidateAttachments(t *testing.T) {
	t.Run("accepts allowed MIME types under limit", func(t *testing.T) {
		atts := []Attachment{
			{Data: []byte("pdf-bytes"), MIMEType: "application/pdf"},
			{Data: []byte("png-bytes"), MIMEType: "image/png"},
			{Data: []byte("jpg-bytes"), MIMEType: "image/jpeg"},
			{Data: []byte("webp-bytes"), MIMEType: "image/webp"},
		}
		if err := ValidateAttachments(atts); err != nil {
			t.Fatalf("expected valid attachments, got %v", err)
		}
	})

	t.Run("rejects disallowed MIME type", func(t *testing.T) {
		err := ValidateAttachments([]Attachment{{Data: []byte("exe"), MIMEType: "application/x-msdownload"}})
		if !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("expected ErrInvalidInput, got %v", err)
		}
	})

	t.Run("rejects single attachment exceeding 10MB", func(t *testing.T) {
		big := make([]byte, MaxAttachmentBytes+1)
		err := ValidateAttachments([]Attachment{{Data: big, MIMEType: "application/pdf"}})
		if !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("expected ErrInvalidInput, got %v", err)
		}
	})

	t.Run("rejects combined attachments exceeding 12MB", func(t *testing.T) {
		chunk := make([]byte, 7*1024*1024)
		err := ValidateAttachments([]Attachment{
			{Data: chunk, MIMEType: "application/pdf"},
			{Data: chunk, MIMEType: "application/pdf"},
		})
		if !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("expected ErrInvalidInput, got %v", err)
		}
	})
}

func TestNormaliseHistoryTurns(t *testing.T) {
	raw := []ChatTurn{
		{Role: ChatRoleModel, Content: "stale intro"},
		{Role: ChatRoleUser, Content: "hello"},
		{Role: ChatRoleUser, Content: "   "},
		{Role: ChatRoleUser, Content: "follow up"},
		{Role: ChatRoleModel, Content: "answer"},
	}

	got := NormaliseHistoryTurns(raw, 10, 1000)
	if len(got) != 2 {
		t.Fatalf("expected 2 turns, got %d: %+v", len(got), got)
	}
	if got[0].Role != ChatRoleUser || got[0].Content != "hello\n\nfollow up" {
		t.Fatalf("unexpected first turn: %+v", got[0])
	}
	if got[1].Role != ChatRoleModel || got[1].Content != "answer" {
		t.Fatalf("unexpected second turn: %+v", got[1])
	}
}
