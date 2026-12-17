package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

// StartReceipt is local Gateway evidence. It contains neither the capability nor the destination.
type StartReceipt struct {
	CommandID, SessionID, CollectionID, BindingID, CallID, ContextID string
	AcceptedAtUTC                                                    time.Time
}

// FinishStart commits the replayable command result and its scoped evidence together.
func (s *Store) FinishStart(ctx context.Context, r StartReceipt, proof string) ([]byte, error) {
	if r.CommandID == "" || r.SessionID == "" || r.CollectionID == "" || r.BindingID == "" ||
		r.CallID == "" || r.ContextID == "" || r.AcceptedAtUTC.IsZero() {
		return nil, errors.New("incomplete start receipt")
	}
	timestamp := utc(r.AcceptedAtUTC)
	payload := map[string]string{"commandId": r.CommandID, "commandType": "call.start",
		"status": "completed", "acceptedAtUtc": timestamp}
	if proof != "" {
		payload["startProof"] = proof
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE commands SET status='completed',result=?,updated_at_utc=?
        WHERE command_id=? AND status IN ('received','executing')`, raw, timestamp, r.CommandID)
	if err != nil {
		return nil, err
	}
	if count, err := res.RowsAffected(); err != nil || count != 1 {
		return nil, errors.New("start command missing or terminal")
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO start_receipts(command_id,session_id,collection_id,binding_id,call_id,context_id,accepted_at_utc)
        VALUES(?,?,?,?,?,?,?)`, r.CommandID, r.SessionID, r.CollectionID, r.BindingID, r.CallID, r.ContextID, timestamp)
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return raw, nil
}

func (s *Store) StartReceipt(ctx context.Context, command string) (StartReceipt, error) {
	var r StartReceipt
	var timestamp string
	err := s.db.QueryRowContext(ctx, `SELECT command_id,session_id,collection_id,binding_id,call_id,context_id,accepted_at_utc
        FROM start_receipts WHERE command_id=?`, command).Scan(&r.CommandID, &r.SessionID, &r.CollectionID, &r.BindingID, &r.CallID, &r.ContextID, &timestamp)
	if err != nil {
		return StartReceipt{}, err
	}
	r.AcceptedAtUTC, err = time.Parse(time.RFC3339Nano, timestamp)
	return r, err
}

// SignedStart is the only portion of the journal safe to forward to Portal.
type SignedStart struct {
	CommandID     string `json:"commandId"`
	AcceptedAtUTC string `json:"acceptedAtUtc"`
	StartProof    string `json:"startProof"`
}

// RecentStarts permits a replacement Gateway session for the same authenticated
// browser identity. Manual results must not displace signed starts from the window.
func (s *Store) RecentStarts(ctx context.Context, agent, user, collection, binding string) ([]SignedStart, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT r.command_id,r.accepted_at_utc,json_extract(CAST(c.result AS TEXT),'$.startProof')
 FROM session_bindings b JOIN start_receipts r ON r.session_id=b.session_id
 JOIN commands c ON c.command_id=r.command_id
 WHERE b.agent_instance_id=? AND b.user_session_id=? AND b.collection_id=? AND b.collection_binding_id=?
 AND r.collection_id=b.collection_id AND r.binding_id=b.collection_binding_id AND c.status='completed'
 AND json_type(CAST(c.result AS TEXT),'$.startProof')='text'
 ORDER BY r.rowid DESC LIMIT 8`, agent, user, collection, binding)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SignedStart
	for rows.Next() {
		var r SignedStart
		if err := rows.Scan(&r.CommandID, &r.AcceptedAtUTC, &r.StartProof); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
