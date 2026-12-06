package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/model"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// AnswerText is what one of the person's chat answers says, as the page
// shows it, for reading it aloud (docs/adr/0054). A message that is not
// theirs, or not an answer, is not found.
func (s *Service) AnswerText(ctx context.Context, actor domain.Actor, message uuid.UUID) (string, error) {
	if err := person(actor); err != nil {
		return "", err
	}
	raw, err := s.store.GetChatAnswer(ctx, sqlcgen.GetChatAnswerParams{ID: message, OwnerID: actor.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", domain.DeniedRead("answer")
	}
	if err != nil {
		return "", fmt.Errorf("read the answer: %w", err)
	}
	var blocks []model.Block
	if err := json.Unmarshal(raw, &blocks); err != nil {
		return "", fmt.Errorf("read the answer: %w", err)
	}
	var parts []string
	for _, b := range blocks {
		if b.Type == model.BlockText && strings.TrimSpace(b.Text) != "" {
			parts = append(parts, b.Text)
		}
	}
	return strings.Join(parts, "\n\n"), nil
}
