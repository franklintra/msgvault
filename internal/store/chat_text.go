package store

import (
	"context"
	"database/sql"
	"fmt"
)

// ReplaceChatMessageTextContext replaces the plain-text body and snippet of an
// archived chat message and leaves its raw payload alone. The search document
// and the embedding state change in the same transaction. Like the chat
// importers, the search document names the sender by phone number.
func (s *Store) ReplaceChatMessageTextContext(ctx context.Context, messageID int64, body string, snippet sql.NullString) error {
	return s.withTxContext(ctx, func(tx *loggedTx) error {
		if err := s.lockMeetingEvidenceWith(ctx, tx, messageID); err != nil {
			return fmt.Errorf("lock chat text write: %w", err)
		}
		q := boundQuerier{ctx: ctx, q: tx}
		if err := s.requireSyncMessageSourceTx(q, messageID); err != nil {
			return err
		}
		row, err := s.loadDerivedEmailText(q, messageID)
		if err != nil {
			return fmt.Errorf("load chat message text: %w", err)
		}
		var phone string
		if err := q.QueryRow(`SELECT COALESCE(p.phone_number, '') FROM messages m
			LEFT JOIN participants p ON p.id = m.sender_id WHERE m.id = ?`, messageID).Scan(&phone); err != nil {
			return fmt.Errorf("load chat message sender: %w", err)
		}
		if phone != "" {
			row.fts.FromAddr = phone
		}
		row.fts.Body = body
		upsert := func(q querier, doc FTSDoc) error { _, err := s.upsertFTSOrUnsearchable(q, doc); return err }
		if err := s.updateMessageDerivedText(q, messageID, sql.NullString{String: body, Valid: true},
			sql.NullString{}, snippet, row.fts, upsert); err != nil {
			return err
		}
		if _, err := q.Exec(`UPDATE messages SET size_estimate = ? WHERE id = ?`, len(body), messageID); err != nil {
			return fmt.Errorf("update chat message size: %w", err)
		}
		return nil
	})
}
