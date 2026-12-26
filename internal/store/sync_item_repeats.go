package store

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
)

// A message that keeps failing records the same error on every sync. Only an
// incremental run bounds what ListUnresolvedSyncItemErrors reads, and IMAP
// sources never have one, so without pruning each read walks every failure the
// source ever had.
const (
	repeatedSyncItemsPerPass  = 100_000
	repeatedSyncItemsPerWrite = 500
)

// repeatedSyncItemsQuery selects errors whose next outcome for the same source
// message is an exact copy. The newer copy answers every latest-outcome
// question the same way. The runs must share a sync type, because file imports
// stay in scope after an incremental run and other runs do not.
const repeatedSyncItemsQuery = `
	SELECT id FROM (
		SELECT i.id, i.status, i.phase, i.error_kind, i.error_message, r.sync_type,
			LEAD(i.status) OVER w AS next_status,
			LEAD(i.phase) OVER w AS next_phase,
			LEAD(i.error_kind) OVER w AS next_kind,
			LEAD(i.error_message) OVER w AS next_message,
			LEAD(r.sync_type) OVER w AS next_type
		FROM sync_run_items i
		JOIN sync_runs r ON r.id = i.sync_run_id
		WHERE i.phase IN ('fetch', 'ingest')
		WINDOW w AS (PARTITION BY r.source_id, i.source_message_id ORDER BY i.id)
	) outcomes
	WHERE status = ? AND next_status = status AND next_phase = phase
	  AND next_kind = error_kind AND next_message = error_message AND next_type = sync_type
	ORDER BY id LIMIT ?`

// PruneRepeatedSyncItemsContext deletes fetch and ingest errors that the next
// outcome of the same message repeats exactly, keeping the newest copy. Runs
// keep their own error counts. One call deletes a bounded number of rows in
// short transactions, so other writers are not held up.
func (s *Store) PruneRepeatedSyncItemsContext(ctx context.Context) (int64, error) {
	rows, err := s.db.QueryContext(ctx, repeatedSyncItemsQuery, SyncRunItemStatusError, repeatedSyncItemsPerPass)
	if err != nil {
		return 0, fmt.Errorf("find repeated sync items: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var ids []any
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return 0, fmt.Errorf("scan repeated sync item: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("find repeated sync items: %w", err)
	}
	if err := rows.Close(); err != nil {
		return 0, fmt.Errorf("find repeated sync items: %w", err)
	}
	var deleted int64
	for chunk := range slices.Chunk(ids, repeatedSyncItemsPerWrite) {
		if err := s.withTxContext(ctx, func(tx *loggedTx) error {
			_, err := tx.ExecContext(ctx, `DELETE FROM sync_run_items WHERE id IN (?`+strings.Repeat(", ?", len(chunk)-1)+`)`, chunk...)
			return err
		}); err != nil {
			return deleted, fmt.Errorf("delete repeated sync items: %w", err)
		}
		deleted += int64(len(chunk))
	}
	if deleted > 0 {
		slog.Info("deleted repeated sync errors", "count", deleted)
	}
	return deleted, nil
}
