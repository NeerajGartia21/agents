package chatbot

import (
	"database/sql"
	"sync"

	"inference/internal/dbdriver"
	"inference/internal/sdk"
	"inference/internal/util"
)

// ---- Read-model DTOs returned to the UI ----

type ConversationSummary struct {
	ID           string `json:"id"`
	Title        string `json:"title"`
	Status       string `json:"status"`
	MessageCount int    `json:"message_count"`
	UpdatedAt    string `json:"updated_at"`
}

type MessageDTO struct {
	Role      string `json:"role"`
	Content   string `json:"content"`
	CreatedAt string `json:"created_at"`
}

type ConversationDetail struct {
	ID       string       `json:"id"`
	Title    string       `json:"title"`
	Status   string       `json:"status"`
	Messages []MessageDTO `json:"messages"`
}

// Store persists conversations and their messages in the chatbot's own database.
// (see deploy/schema/conversations.sql).
type Store struct {
	db *dbdriver.DB
	mu sync.Mutex // serialise writes (keeps SQLite happy)
}

// OpenStore opens the conversations database (CONVERSATIONS_DATABASE_URL,
// defaulting to a local SQLite file).
func OpenStore() (*Store, error) {
	db, err := dbdriver.Open("CONVERSATIONS_DATABASE_URL", "sqlite:///./conversations.db")
	if err != nil {
		return nil, err
	}
	return &Store{db: db}, nil
}

// SaveTurn upserts the conversation and appends the user + assistant messages.
// Content is PII-redacted before being persisted, so raw PII is never stored.
// The conversation is owned by userID so it only shows for that caller.
func (s *Store) SaveTurn(userID, sessionID, userText, assistantText, status string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	var existing string
	err := s.db.Conn.QueryRow(s.db.Rebind(`SELECT id FROM conversations WHERE id = ?`), sessionID).Scan(&existing)
	if err == sql.ErrNoRows {
		title := sdk.Redact(userText)
		if title == "" {
			title = "New conversation"
		}
		if len(title) > 60 {
			title = title[:60]
		}
		if _, err := s.db.Conn.Exec(s.db.Rebind(
			`INSERT INTO conversations (id,user_id,title,status,created_at,updated_at) VALUES (?,?,?,?,?,?)`),
			sessionID, userID, title, "active", util.NowISO(), util.NowISO()); err != nil {
			return err
		}
	} else if err != nil {
		return err
	} else {
		if _, err := s.db.Conn.Exec(s.db.Rebind(`UPDATE conversations SET updated_at=? WHERE id=?`),
			util.NowISO(), sessionID); err != nil {
			return err
		}
	}

	if userText != "" {
		if _, err := s.db.Conn.Exec(s.db.Rebind(
			`INSERT INTO messages (id,conversation_id,role,content,created_at) VALUES (?,?,?,?,?)`),
			util.UUID(), sessionID, "user", sdk.Redact(userText), util.NowISO()); err != nil {
			return err
		}
	}
	if assistantText != "" && status == "success" {
		if _, err := s.db.Conn.Exec(s.db.Rebind(
			`INSERT INTO messages (id,conversation_id,role,content,created_at) VALUES (?,?,?,?,?)`),
			util.UUID(), sessionID, "assistant", sdk.Redact(assistantText), util.NowISO()); err != nil {
			return err
		}
	}
	return nil
}

// ListConversations returns a single user's conversations, newest first.
func (s *Store) ListConversations(userID string) ([]ConversationSummary, error) {
	// Single query with a LEFT JOIN so we never run a nested query while the
	// outer result set is open (which would deadlock on SQLite's single conn).
	rows, err := s.db.Conn.Query(s.db.Rebind(
		`SELECT c.id, c.title, c.status, c.updated_at, COUNT(m.id)
		 FROM conversations c
		 LEFT JOIN messages m ON m.conversation_id = c.id
		 WHERE c.user_id = ?
		 GROUP BY c.id, c.title, c.status, c.updated_at
		 ORDER BY c.updated_at DESC`), userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []ConversationSummary{}
	for rows.Next() {
		var c ConversationSummary
		if err := rows.Scan(&c.ID, &c.Title, &c.Status, &c.UpdatedAt, &c.MessageCount); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// GetConversation returns a conversation with its messages, or nil if it is
// missing or not owned by userID (so ids can't be opened across users).
func (s *Store) GetConversation(id, userID string) (*ConversationDetail, error) {
	var detail ConversationDetail
	err := s.db.Conn.QueryRow(s.db.Rebind(`SELECT id,title,status FROM conversations WHERE id = ? AND user_id = ?`), id, userID).
		Scan(&detail.ID, &detail.Title, &detail.Status)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	rows, err := s.db.Conn.Query(s.db.Rebind(
		`SELECT role,content,created_at FROM messages WHERE conversation_id = ? ORDER BY created_at`), id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	detail.Messages = []MessageDTO{}
	for rows.Next() {
		var m MessageDTO
		if err := rows.Scan(&m.Role, &m.Content, &m.CreatedAt); err != nil {
			return nil, err
		}
		detail.Messages = append(detail.Messages, m)
	}
	return &detail, rows.Err()
}

// CancelConversation marks a conversation cancelled. Returns false if it is not
// found or not owned by userID.
func (s *Store) CancelConversation(id, userID string) (bool, error) {
	res, err := s.db.Conn.Exec(s.db.Rebind(
		`UPDATE conversations SET status='cancelled', updated_at=? WHERE id=? AND user_id=?`),
		util.NowISO(), id, userID)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}
